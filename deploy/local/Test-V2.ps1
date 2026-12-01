[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$namespace = 'projectpoutine-v2'
$cluster = 'projectpoutine-v2-dev'
$context = "k3d-$cluster"
$server = "$context-server-0"
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubeconfig = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$dockerBin = 'C:/Program Files/Docker/Docker/resources/bin'
$docker = Join-Path $dockerBin 'docker.exe'
$kubectl = Join-Path $dockerBin 'kubectl.exe'
$services = @('postgres', 'redis', 'jetstream')
$id = [Guid]::NewGuid().ToString('N').Substring(0, 20)
$client = "qa-client-$id"
$positive = "qa-positive-$id"
$canary = "qa-canary-$id"
$busybox = 'docker.io/library/busybox:1.37.0@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec'
$natsBox = 'docker.io/natsio/nats-box:0.19.2@sha256:8031d190c7ee24081f3f27cc939fb647a1eeb29ebb5c60fef9b5b6c7a846d6a2'

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=125s @args
    if ($LASTEXITCODE -ne 0) { throw 'Kubernetes check failed.' }
}

function Invoke-Docker {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'Docker inventory check failed.' }
}

function Save-ExternalInventory {
    $containers = @(Invoke-Docker ps -aq --no-trunc)
    $metadata = [ordered]@{
        containers = @()
        networks = @(Invoke-Docker network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $context } | Sort-Object)
        volumes = @(Invoke-Docker volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @("$cluster-storage", "$context-images") } | Sort-Object)
        kubeconfig = 'absent'
    }
    if ($containers.Count -gt 0) {
        $metadata.containers = @(Invoke-Docker inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @containers |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $defaultConfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $defaultConfig) {
        $metadata.kubeconfig = (Get-FileHash -LiteralPath $defaultConfig).Hash
    }
    return ($metadata | ConvertTo-Json -Compress -Depth 5)
}

function New-CheckPod {
    param($Name, $Labels, $Containers)
    return @{
        apiVersion = 'v1'; kind = 'Pod'
        metadata = @{ name = $Name; namespace = $namespace; labels = $Labels }
        spec = @{ automountServiceAccountToken = $false; restartPolicy = 'Never'; containers = $Containers }
    }
}

function New-CheckContainer {
    param($Name, $Image, $Environment = @(), $Command = @('sh', '-c', 'sleep 900'))
    return @{
        name = $Name; image = $Image; env = $Environment; command = $Command
        resources = @{ requests = @{ cpu = '5m'; memory = '8Mi' }; limits = @{ cpu = '150m'; memory = '96Mi' } }
    }
}

function New-SecretEnvironment {
    param($Name, $Key)
    return @{ name = $Name; valueFrom = @{ secretKeyRef = @{ name = 'foundation-auth'; key = $Key } } }
}

function Invoke-CheckShell {
    param($Pod, $Container, $Script)
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n", "`n") + "`n"))
    Invoke-Kube -n $namespace exec $Pod -c $Container '--' sh -ec "printf %s $encoded | base64 -d | sh -se -- $id"
}

function Get-StorageIdentity {
    foreach ($service in $services) {
        $claim = Invoke-Kube -n $namespace get pvc "data-$service-0" -o json | ConvertFrom-Json
        if ($claim.status.phase -ne 'Bound' -or !$claim.metadata.uid -or !$claim.spec.volumeName) {
            throw "Missing bound claim for $service."
        }
        $volume = Invoke-Kube get pv $claim.spec.volumeName -o json | ConvertFrom-Json
        $volumePath = $volume.spec.local.path
        if ($volume.spec.claimRef.namespace -ne $namespace -or $volume.spec.claimRef.uid -ne $claim.metadata.uid -or
            $volumePath -notlike '/var/lib/rancher/k3s/storage/*') {
            throw "Unexpected backing storage for $service."
        }
        [pscustomobject]@{ Service = $service; Claim = $claim.metadata.uid; Volume = $volume.metadata.uid; Path = $volumePath }
    }
}

$pgSetup = @'
export PGHOST=postgres PGDATABASE=poutine_v2 PGUSER=v2_bootstrap PGCONNECT_TIMEOUT=5
schema="qa_$1"
owner="${schema}_owner"
runtime="${schema}_runtime"
password=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
umask 077
printf '%s\n' "$password" > /tmp/qa-password
psql -Xq -v ON_ERROR_STOP=1 -v schema="$schema" -v owner="$owner" -v runtime="$runtime" -v password="$password" <<'SQL'
CREATE ROLE :owner NOLOGIN NOSUPERUSER NOBYPASSRLS;
CREATE ROLE :runtime LOGIN PASSWORD :'password' NOSUPERUSER NOBYPASSRLS;
CREATE SCHEMA :schema AUTHORIZATION :owner;
SET ROLE :owner;
SET search_path TO :schema;
CREATE TABLE markers (tenant text NOT NULL, marker text NOT NULL, PRIMARY KEY (tenant, marker));
INSERT INTO markers VALUES ('tenant-a', 'durable-a'), ('tenant-b', 'durable-b');
ALTER TABLE markers ENABLE ROW LEVEL SECURITY;
ALTER TABLE markers FORCE ROW LEVEL SECURITY;
CREATE POLICY context_tenant ON markers
    USING (tenant = current_setting('app.current_tenant', true))
    WITH CHECK (tenant = current_setting('app.current_tenant', true));
GRANT USAGE ON SCHEMA :schema TO :runtime;
GRANT SELECT, INSERT, UPDATE, DELETE ON markers TO :runtime;
SQL
'@

$pgCheck = @'
export PGHOST=postgres PGDATABASE=poutine_v2 PGCONNECT_TIMEOUT=5
schema="qa_$1"
export PGUSER="${schema}_runtime"
export PGPASSWORD="$(cat /tmp/qa-password)"
psql -Xq -v ON_ERROR_STOP=1 -v schema="$schema" -v runtime="$PGUSER" <<'SQL'
SET search_path TO :schema;
SELECT set_config('qa.runtime_role', :'runtime', false) AS qa_runtime \gset
DO $$ BEGIN
    IF current_user <> current_setting('qa.runtime_role')
        OR EXISTS (SELECT FROM pg_roles WHERE rolname = current_user AND (rolsuper OR rolbypassrls OR rolcreaterole))
        OR has_schema_privilege(current_schema(), 'CREATE') OR has_table_privilege('markers', 'TRUNCATE')
        OR NOT EXISTS (SELECT FROM pg_class WHERE oid = 'markers'::regclass AND relrowsecurity AND relforcerowsecurity)
        OR EXISTS (SELECT FROM markers)
    THEN RAISE EXCEPTION 'Runtime role, table posture or missing tenant context failed'; END IF;
END $$;
BEGIN;
SET LOCAL app.current_tenant = 'tenant-a';
DO $$ BEGIN
    IF (SELECT array_agg(marker ORDER BY marker) FROM markers) IS DISTINCT FROM ARRAY['durable-a']
    THEN RAISE EXCEPTION 'Tenant A did not see exactly its durable marker'; END IF;
    UPDATE markers SET marker = 'qa-overwrite' WHERE tenant = 'tenant-b';
    IF FOUND THEN RAISE EXCEPTION 'Tenant A updated tenant B'; END IF;
    BEGIN
        INSERT INTO markers VALUES ('tenant-b', 'qa-cross-tenant');
        RAISE EXCEPTION 'Cross-tenant insert was allowed';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;
COMMIT;
DO $$ BEGIN
    IF EXISTS (SELECT FROM markers) THEN RAISE EXCEPTION 'Tenant A leaked across commit'; END IF;
END $$;
BEGIN;
SET LOCAL app.current_tenant = 'tenant-b';
DO $$ BEGIN
    IF (SELECT array_agg(marker ORDER BY marker) FROM markers) IS DISTINCT FROM ARRAY['durable-b']
    THEN RAISE EXCEPTION 'Tenant B did not see exactly its durable marker'; END IF;
END $$;
ROLLBACK;
DO $$ BEGIN
    IF EXISTS (SELECT FROM markers) THEN RAISE EXCEPTION 'Tenant B leaked across rollback'; END IF;
END $$;
SQL
'@

$pgCleanup = @'
export PGHOST=postgres PGDATABASE=poutine_v2 PGUSER=v2_bootstrap PGCONNECT_TIMEOUT=5
schema="qa_$1"
psql -Xq -v ON_ERROR_STOP=1 -v schema="$schema" -v owner="${schema}_owner" -v runtime="${schema}_runtime" <<'SQL'
DROP SCHEMA IF EXISTS :schema CASCADE;
DROP ROLE IF EXISTS :runtime;
DROP ROLE IF EXISTS :owner;
SQL
'@

$redisSetup = @'
test "$(env -u REDISCLI_AUTH redis-cli -h redis --raw PING)" = "NOAUTH Authentication required."
test "$(redis-cli -h redis --raw SET "qa:$1" "$1" NX EX 900)" = OK
'@
$redisCheck = @'
test "$(redis-cli -h redis --raw GET "qa:$1")" = "$1"
'@
$redisCleanup = @'
redis-cli -h redis --raw DEL "qa:$1" >/dev/null
'@

$natsCommon = @'
stream="QA_$1"
subject="qa.$1"
run_nats() { nats --server nats://jetstream:4222 --user foundation --password "$NATS_PASSWORD" --timeout 5s "$@"; }

'@
$natsSetup = $natsCommon + @'
if nats --server nats://jetstream:4222 --timeout 3s stream ls >/tmp/qa-noauth 2>&1; then
    echo 'Unauthenticated JetStream command was allowed'; exit 1
fi
grep -Eiq 'authorization|authentication' /tmp/qa-noauth
run_nats stream add "$stream" --subjects "$subject" --storage file --retention limits --max-age 15m --defaults >/dev/null
run_nats consumer add "$stream" verifier --pull --deliver all --ack explicit --defaults >/dev/null
first=$(run_nats request "$subject" "$1-first" --raw)
second=$(run_nats request "$subject" "$1-second" --raw)
echo "$first" | grep -Eq '"seq"[[:space:]]*:[[:space:]]*1[},]'
echo "$second" | grep -Eq '"seq"[[:space:]]*:[[:space:]]*2[},]'
run_nats consumer next "$stream" verifier --count 1 --ack | grep -Fq "$1-first"
'@
$natsCheck = $natsCommon + @'
run_nats consumer next "$stream" verifier --count 1 --ack | grep -Fq "$1-second"
'@
$natsCleanup = $natsCommon + @'
if run_nats stream info "$stream" >/dev/null 2>&1; then
    run_nats stream rm "$stream" --force >/dev/null
fi
'@

if ((Invoke-Docker context inspect desktop-linux --format '{{.Endpoints.docker.Host}}') -ne 'npipe:////./pipe/dockerDesktopLinuxEngine') {
    throw 'Expected the local Docker Desktop Linux endpoint.'
}
$dockerNode = (Invoke-Docker inspect $server | ConvertFrom-Json)[0]
if (!(Test-Path -LiteralPath $kubeconfig) -or
    (Invoke-Kube config current-context) -ne $context -or
    (Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472' -or
    $dockerNode.Config.Labels.'projectpoutine.version' -ne 'v2' -or
    (Invoke-Kube get node $server -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'V2 Docker and Kubernetes ownership checks failed.'
}

$externalBefore = Save-ExternalInventory
$storageBefore = @(Get-StorageIdentity)
if (@($storageBefore.Path | Sort-Object -Unique).Count -ne $services.Count) { throw 'Storage paths are shared.' }
$postgresImage = Invoke-Kube -n $namespace get statefulset postgres -o 'jsonpath={.spec.template.spec.containers[0].image}'
$redisImage = Invoke-Kube -n $namespace get statefulset redis -o 'jsonpath={.spec.template.spec.containers[0].image}'
$manifest = @{
    apiVersion = 'v1'; kind = 'List'; items = @(
        (New-CheckPod $client @{ 'app.kubernetes.io/component' = 'foundation-check'; 'qa-run' = $id; 'qa-role' = 'client' } @(
            (New-CheckContainer 'postgres' $postgresImage @((New-SecretEnvironment 'PGPASSWORD' 'postgres-password')))
            (New-CheckContainer 'redis' $redisImage @((New-SecretEnvironment 'REDISCLI_AUTH' 'redis-password')))
            (New-CheckContainer 'nats' $natsBox @((New-SecretEnvironment 'NATS_PASSWORD' 'nats-password')))
            (New-CheckContainer 'probe' $busybox)
        ))
        (New-CheckPod $positive @{ 'qa-run' = $id; 'qa-role' = 'positive' } @((New-CheckContainer 'probe' $busybox)))
        (New-CheckPod $canary @{ 'qa-run' = $id; 'qa-role' = 'canary' } @(
            (New-CheckContainer 'http' $busybox @() @('sh','-ec','mkdir -p /tmp/www; echo v2-canary > /tmp/www/index.html; exec httpd -f -p 8080 -h /tmp/www'))
        ))
        @{ apiVersion = 'networking.k8s.io/v1'; kind = 'NetworkPolicy'; metadata = @{ name = $canary; namespace = $namespace; labels = @{ 'qa-run' = $id } }
           spec = @{ podSelector = @{ matchLabels = @{ 'qa-run' = $id; 'qa-role' = 'canary' } }; policyTypes = @('Ingress'); ingress = @(@{
               from = @(@{ podSelector = @{ matchLabels = @{ 'qa-run' = $id } } }); ports = @(@{ protocol = 'TCP'; port = 8080 })
           }) } }
        @{ apiVersion = 'networking.k8s.io/v1'; kind = 'NetworkPolicy'; metadata = @{ name = $positive; namespace = $namespace; labels = @{ 'qa-run' = $id } }
           spec = @{ podSelector = @{ matchLabels = @{ 'qa-run' = $id; 'qa-role' = 'positive' } }; policyTypes = @('Egress'); egress = @(@{
               to = @(@{ podSelector = @{ matchLabels = @{ 'qa-run' = $id; 'qa-role' = 'canary' } } }); ports = @(@{ protocol = 'TCP'; port = 8080 })
           }) } }
    )
}

$cleanupChecks = @()
try {
    $manifest | ConvertTo-Json -Compress -Depth 20 | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace create -f -
    if ($LASTEXITCODE -ne 0) { throw 'Could not create isolated verification workloads.' }
    Invoke-Kube -n $namespace wait --for=condition=Ready "pod/$client" "pod/$positive" "pod/$canary" --timeout=120s
    $canaryIp = Invoke-Kube -n $namespace get pod $canary -o 'jsonpath={.status.podIP}'
    $postgresIp = Invoke-Kube -n $namespace get pod postgres-0 -o 'jsonpath={.status.podIP}'
    foreach ($address in @($canaryIp, $postgresIp)) {
        if ($address -notmatch '^\d{1,3}(\.\d{1,3}){3}$') { throw 'Expected V2 IPv4 pod address.' }
    }
    Invoke-CheckShell $positive 'probe' ('test "$(wget -qO- -T 5 http://{0}:8080)" = v2-canary' -f $canaryIp)
    Invoke-CheckShell $client 'probe' ('if wget -qO- -T 3 http://{0}:8080; then exit 1; fi' -f $canaryIp)
    Invoke-CheckShell $positive 'probe' ('if timeout 5 nc -w 3 {0} 5432 </dev/null; then exit 1; fi' -f $postgresIp)
    Write-Output 'Network policy passed against a reachable V2-only canary and a denied database path.'

    $cleanupChecks += @{ Container = 'postgres'; Script = $pgCleanup }
    Invoke-CheckShell $client 'postgres' $pgSetup
    Invoke-CheckShell $client 'postgres' $pgCheck
    $cleanupChecks += @{ Container = 'redis'; Script = $redisCleanup }
    Invoke-CheckShell $client 'redis' $redisSetup
    Invoke-CheckShell $client 'redis' $redisCheck
    $cleanupChecks += @{ Container = 'nats'; Script = $natsCleanup }
    Invoke-CheckShell $client 'nats' $natsSetup
    Write-Output 'Authenticated markers committed. PostgreSQL runtime isolation and same-session reuse passed.'

    foreach ($service in $services) {
        $pod = "$service-0"
        $oldUid = Invoke-Kube -n $namespace get pod $pod -o 'jsonpath={.metadata.uid}'
        Invoke-Kube -n $namespace delete pod $pod --timeout=75s
        Invoke-Kube -n $namespace rollout status "statefulset/$service" --timeout=120s
        $newUid = Invoke-Kube -n $namespace get pod $pod -o 'jsonpath={.metadata.uid}'
        if (!$oldUid -or !$newUid -or $newUid -eq $oldUid) { throw "Pod recreation for $service not proved." }
    }
    if ((@(Get-StorageIdentity) | ConvertTo-Json -Compress) -ne ($storageBefore | ConvertTo-Json -Compress)) {
        throw 'Backing storage changed during pod recreation.'
    }
    Invoke-CheckShell $client 'postgres' $pgCheck
    Invoke-CheckShell $client 'redis' $redisCheck
    Invoke-CheckShell $client 'nats' $natsCheck
    Write-Output 'PostgreSQL, Redis and JetStream markers plus the JetStream consumer offset survived pod recreation.'
} finally {
    $cleanupFailures = @()
    foreach ($check in $cleanupChecks) {
        try { Invoke-CheckShell $client $check.Container $check.Script } catch { $cleanupFailures += $check.Container }
    }
    Invoke-Kube -n $namespace delete 'pod,networkpolicy' -l "qa-run=$id" --ignore-not-found --timeout=75s
    if ($cleanupFailures.Count -gt 0) { throw "Check marker cleanup failed for run $id in $($cleanupFailures -join ', ')." }
    if ((Save-ExternalInventory) -ne $externalBefore) { throw 'Non-V2 Docker inventory or default kubeconfig changed during verification.' }
}
Write-Output 'V2 foundation verification passed. Non-V2 Docker inventory and default kubeconfig match the baseline.'
