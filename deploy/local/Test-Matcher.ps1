[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$node = (Get-Command node.exe -CommandType Application).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$run = 'matcher-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$transport = Join-Path $scratch 'https.js'
$ca = Join-Path $scratch 'ca.pem'
$tunnels = @{}
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=80s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes matcher QA failed for $($args[0])." }
}

function Invoke-DockerRead {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'Docker inventory could not be verified.' }
}

function Get-ExternalInventory {
    $ids = @(Invoke-DockerRead ps -aq --no-trunc)
    $inventory = [ordered]@{
        containers = @()
        networks = @(Invoke-DockerRead network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $context } | Sort-Object)
        volumes = @(Invoke-DockerRead volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @('projectpoutine-v2-dev-storage',"$context-images") } | Sort-Object)
        kubeconfig = 'absent'
    }
    if ($ids.Count) {
        $inventory.containers = @(Invoke-DockerRead inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @ids |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $defaultConfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $defaultConfig) { $inventory.kubeconfig = (Get-FileHash -LiteralPath $defaultConfig).Hash }
    return $inventory | ConvertTo-Json -Depth 5 -Compress
}

function Get-Dependencies {
    $pods = Invoke-Kube -n $namespace get pod -o json | ConvertFrom-Json
    $claims = Invoke-Kube -n $namespace get pvc -o json | ConvertFrom-Json
    $identities = @()
    foreach ($name in @('postgres','jetstream','workflow','history-relay','history-projector','platform-system')) {
        $matched = @($pods.items | Where-Object { $_.metadata.labels.'app.kubernetes.io/name' -eq $name -and !$_.metadata.deletionTimestamp })
        if ($matched.Count -ne 1 -or !$matched[0].status.containerStatuses[0].ready) { throw "$name is not Ready exactly once." }
        $identities += "$name=$($matched[0].metadata.uid):$($matched[0].status.containerStatuses[0].imageID)"
    }
    foreach ($name in @('data-postgres-0','data-redis-0','data-jetstream-0')) {
        $matched = @($claims.items | Where-Object { $_.metadata.name -eq $name -and $_.status.phase -eq 'Bound' })
        if ($matched.Count -ne 1 -or !$matched[0].spec.volumeName) { throw "$name is not bound." }
        $identities += "$name=$($matched[0].metadata.uid):$($matched[0].spec.volumeName)"
    }
    return $identities -join '|'
}

function Start-Tunnel([string] $Service, [int] $Port) {
    if ($tunnels[$Service] -and !$tunnels[$Service].HasExited) { return }
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
    try { $listener.Start() } catch { return } finally { $listener.Stop() }
    $argsList = @('--kubeconfig',('"{0}"' -f $kubeconfig),'--context',$context,'-n',$namespace,
        'port-forward','--address','127.0.0.1',"service/$Service","${Port}:8443")
    $tunnels[$Service] = Start-Process -FilePath $kubectl -ArgumentList $argsList -WindowStyle Hidden -PassThru
}

function Stop-Tunnel([string] $Service) {
    $process = $tunnels[$Service]
    if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
}

function Wait-Health([string] $Service, [int] $Port, [switch] $Operator) {
    for ($i = 0; $i -lt 40; $i++) {
        Start-Tunnel $Service $Port
        $response = Invoke-Http /healthz -Operator:$Operator
        if ($response.status -eq 204) { return }
        Start-Sleep -Milliseconds 400
    }
    throw "$Service HTTPS health did not return 204."
}

function Initialize-Transport {
    @'
const fs = require('node:fs')
const {request} = require('node:https')
const input = JSON.parse(fs.readFileSync(0,'utf8'))
const ca = fs.readFileSync(input.ca)
function send(call) {
    return new Promise(resolve => {
        const url = new URL(call.url)
        const body = call.body ? JSON.stringify(call.body) : ''
        const headers = {Accept:'application/json'}
        if (call.bearer) headers.Authorization = 'Bearer ' + call.bearer
        if (call.cookie) headers.Cookie = call.cookie
        if (body) Object.assign(headers,{Origin:url.origin,'Content-Type':'application/json','Content-Length':Buffer.byteLength(body)})
        const req = request(url,{ca, method:body?'POST':'GET', headers, rejectUnauthorized:true}, response => {
            let text = ''
            response.setEncoding('utf8')
            response.on('data', part => {text += part})
            response.on('end', () => {
                let value
                try {value = JSON.parse(text)} catch {}
                resolve({status:response.statusCode,retry:response.headers['retry-after'],value,cookie:response.headers['set-cookie']?.[0]?.split(';')[0]})
            })
        })
        req.on('error', error => resolve({status:0,error:error.code}))
        req.setTimeout(8000, () => req.destroy(new Error('timeout')))
        req.end(body)
    })
}
Promise.all(input.calls.map(send)).then(results=>console.log(JSON.stringify(results)))
'@ | Set-Content -LiteralPath $transport -Encoding ASCII
}

function New-Call([string] $Path, [hashtable] $Data, [string] $Cookie, [switch] $Operator) {
    $base = if ($Operator) { $operatorBase } else { $tenantBase }
    $value = @{url="$base$Path";body=$Data;cookie=$Cookie}
    if ($Operator) { $value.bearer = $operatorToken }
    return $value
}

function Invoke-Calls([object[]] $Calls) {
    $output = @{ca=$ca;calls=$Calls} | ConvertTo-Json -Compress -Depth 30 | & $node $transport
    if ($LASTEXITCODE -ne 0) { throw 'Matcher HTTPS harness failed.' }
    $results = $output | ConvertFrom-Json
    return $results
}

function Invoke-Http([string] $Path, [hashtable] $Data, [string] $Cookie, [switch] $Operator) {
    return Invoke-Calls @((New-Call $Path $Data $Cookie -Operator:$Operator))
}

function Expect-Http($Response, [int[]] $Codes, [string] $Scenario) {
    if ($Response.status -notin $Codes) {
        throw "$Scenario returned HTTP $($Response.status), expected $($Codes -join '/')."
    }
    return $Response.value
}

function Assert-UUID([string] $Value) {
    if ($Value -notmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Expected an exact QA UUID.' }
}

function Invoke-Database([string] $SQL) {
    $shell = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB'
    $argsList = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,
        'exec','-i','postgres-0','--','sh','-ec',$shell)
    $output = $SQL | & $kubectl @argsList
    if ($LASTEXITCODE -ne 0) { throw 'Matcher database verification failed.' }
    return $output
}

function New-MatcherTenant([string] $Suffix) {
    $slug = "$run-$Suffix"
    $email = 'matcher-admin@example.invalid'
    $password = 'MatcherQa!' + [Guid]::NewGuid().ToString('N')
    $tenant = Expect-Http (Invoke-Http /api/tenants @{slug=$slug;name="Matcher QA $Suffix";email=$email;password=$password;displayName="Matcher Admin $Suffix"} -Operator) @(201) 'Provision matcher QA tenant'
    $login = Invoke-Http /api/login @{tenant=$slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in matcher QA Admin' | Out-Null
    Assert-UUID $tenant.id
    return @{Id=$tenant.id;Slug=$slug;Cookie=$login.cookie}
}

function New-MatcherAgent($Tenant, [string] $Suffix, [object[]] $Queues) {
    $email = "matcher-agent-$Suffix@example.invalid"
    $password = 'MatcherQa!' + [Guid]::NewGuid().ToString('N')
    $agent = Expect-Http (Invoke-Http /api/admin/agents @{email=$email;password=$password;displayName="Matcher Agent $Suffix"} $Tenant.Cookie) @(201) 'Create matcher QA Agent'
    $login = Invoke-Http /api/login @{tenant=$Tenant.Slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in matcher QA Agent' | Out-Null
    Assert-UUID $agent.id
    foreach ($queue in $Queues) {
        Expect-Http (Invoke-Http /api/admin/members @{queueId=$queue.id;agentId=$agent.id} $Tenant.Cookie) @(200) 'Assign matcher Agent membership' | Out-Null
    }
    return @{Id=$agent.id;Cookie=$login.cookie}
}

function New-MatcherQueue($Tenant, [string] $Suffix) {
    return Expect-Http (Invoke-Http /api/admin/queues @{name="Matcher QA $Suffix"} $Tenant.Cookie) @(201) 'Create matcher QA queue'
}

function New-MatcherWork($Tenant, $Queue, [string] $Suffix) {
    $work = Expect-Http (Invoke-Http /api/admin/interactions @{queueId=$Queue.id;externalId="$run-$Suffix";subject="Matcher QA $Suffix"} $Tenant.Cookie) @(201) 'Admit matcher QA interaction'
    Assert-UUID $work.id
    return $work
}

function Invoke-RedisScript([string] $Script) {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n") + "`n"))
    $shell = "tr -cd 'a-zA-Z0-9+/=' | base64 -d | sh -se"
    $argsList = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,
        'exec','-i','redis-0','--','sh','-ec',$shell)
    $lines = $encoded | & $kubectl @argsList
    if ($LASTEXITCODE -ne 0) { throw 'Redis scope or disposable generation verification failed.' }
    return $lines
}

function Test-MatcherACL($Tenant) {
    Assert-UUID $Tenant.Id
    $encoded = Invoke-Kube -n $namespace get secret platform-matcher-redis -o 'jsonpath={.data.password}'
    $password = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded))
    if ($password -cnotmatch '^[a-f0-9]{64}$') { throw 'Unexpected V2 matcher credential shape.' }
    $script = @'
export REDISCLI_AUTH=MATCHER_PASSWORD
matcher() { redis-cli -e --raw --user v2_matcher "$@"; }
test "$(matcher EVAL "return redis.call('SET', KEYS[1], ARGV[1], 'PX', 10000)" 1 "SCOPED_KEY" '[]')" = OK
denied=$(matcher CONFIG GET dir 2>&1 || true)
printf '%s' "$denied" | grep -q NOPERM
denied=$(matcher EVAL "return redis.call('SET', KEYS[1], 'fixture', 'PX', 1000)" 1 "OUTSIDE_KEY" 2>&1 || true)
printf '%s' "$denied" | grep -Eq 'NOPERM|ACL failure|no permissions'
echo acl-verified
'@
    $script = $script.Replace('MATCHER_PASSWORD',$password).
        Replace('SCOPED_KEY',"poutine:v2:match:$($Tenant.Id):$run").
        Replace('OUTSIDE_KEY',"qa:outside-v2-matcher:$run")
    if ((Invoke-RedisScript $script) -ne 'acl-verified') {
        throw 'Matcher identity did not demonstrate both authorized preparation and denied broad access.'
    }
}

function Get-MatcherGenerationKeys($Tenant) {
    Assert-UUID $Tenant.Id
    return Invoke-RedisScript "redis-cli -e --raw --scan --pattern 'poutine:v2:match:$($Tenant.Id):*'"
}

function Assert-PreparedGeneration($Tenant, $Work1, $Agent1, $Work2, $Agent2) {
    Assert-UUID $Tenant.Id
    $keys = @(Get-MatcherGenerationKeys $Tenant | Where-Object {$_ -cmatch "^poutine:v2:match:$($Tenant.Id):[a-f0-9]{32}$"})
    if ($keys.Count -ne 1) { throw 'Expected exactly one real Redis generation for this fixture batch.' }
    $key = $keys[0]
    $values = @(Invoke-RedisScript "redis-cli -e --raw pttl '$key' && redis-cli -e --raw get '$key'")
    if ($values.Count -ne 2 -or [int] $values[0] -le 0 -or [int] $values[0] -gt 10000) {
        throw 'Prepared Redis generation was missing or outside its ten-second TTL.'
    }
    $candidates = $values[1] | ConvertFrom-Json
    if ($candidates.Count -ne 2 -or $candidates[0].id -ne $Work1.id -or $candidates[0].agentId -ne $Agent1.Id -or
        $candidates[1].id -ne $Work2.id -or $candidates[1].agentId -ne $Agent2.Id -or
        $candidates[0].revision -ne '1' -or $candidates[1].revision -ne '1') {
        throw 'Observed Redis generation does not contain the expected deterministic proposal.'
    }
    return $key
}

function Get-RedisIdentity {
    $stateful = Invoke-Kube -n $namespace get statefulset redis -o json | ConvertFrom-Json
    $pod = Invoke-Kube -n $namespace get pod redis-0 -o json | ConvertFrom-Json
    $claim = Invoke-Kube -n $namespace get pvc data-redis-0 -o json | ConvertFrom-Json
    $pv = Invoke-Kube get pv $claim.spec.volumeName -o json | ConvertFrom-Json
    if ($stateful.metadata.namespace -ne $namespace -or $stateful.spec.replicas -ne 1 -or
        $stateful.status.readyReplicas -ne 1 -or $stateful.spec.serviceName -ne 'redis' -or
        $stateful.spec.template.metadata.labels.'app.kubernetes.io/component' -ne 'foundation-data' -or
        $stateful.spec.template.spec.containers[0].image -ne 'docker.io/library/redis:7.4-alpine@sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe' -or
        !$pod.status.containerStatuses[0].ready -or $pod.metadata.ownerReferences[0].uid -ne $stateful.metadata.uid -or
        $claim.status.phase -ne 'Bound' -or $pv.spec.claimRef.namespace -ne $namespace -or
        $pv.spec.claimRef.uid -ne $claim.metadata.uid -or $pv.spec.local.path -notlike '/var/lib/rancher/k3s/storage/*') {
        throw 'Cannot establish exact Ready V2 Redis ownership and local PVC identity.'
    }
    return @{Stateful=$stateful.metadata.uid;Pod=$pod.metadata.uid;Image=$pod.status.containerStatuses[0].imageID;PVC=$claim.metadata.uid;Volume=$pv.metadata.uid}
}

function Restore-Redis($Expected) {
    $stateful = Invoke-Kube -n $namespace get statefulset redis -o json | ConvertFrom-Json
    if ($stateful.metadata.uid -ne $Expected.Stateful -or $stateful.metadata.namespace -ne $namespace) {
        throw 'Refusing to restore a different Redis stateful workload.'
    }
    Invoke-Kube -n $namespace scale statefulset/redis --replicas=1
    Invoke-Kube -n $namespace rollout status statefulset/redis --timeout=75s
}

function Assert-RoutingCommit($Tenant, $Older, $Newest, $Blocked, $SecondQueue, $Agent1, $Agent2, [string] $OlderState) {
    foreach ($uuid in @($Tenant.Id,$Older.id,$Newest.id,$Blocked.id,$SecondQueue.id,$Agent1.Id,$Agent2.Id)) { Assert-UUID $uuid }
    if ($OlderState -notin @('offered','active')) { throw 'Unexpected supplied QA state.' }
    $sql = @"
SELECT (SELECT count(*)=1 FROM v2_routing.interactions WHERE tenant_id='$($Tenant.Id)' AND id='$($Older.id)' AND state='$OlderState' AND assigned_agent_id='$($Agent1.Id)')
   AND (SELECT count(*)=1 FROM v2_routing.interactions WHERE tenant_id='$($Tenant.Id)' AND id='$($Newest.id)' AND state='offered' AND assigned_agent_id='$($Agent2.Id)')
   AND (SELECT count(*)=2 FROM v2_routing.interactions WHERE tenant_id='$($Tenant.Id)' AND id IN ('$($Blocked.id)','$($SecondQueue.id)') AND state='pending')
   AND (SELECT count(*)=1 FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$($Older.id)' AND revision=2 AND event_kind='offer.created' AND agent_id='$($Agent1.Id)')
   AND (SELECT count(*)=1 FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$($Newest.id)' AND revision=2 AND event_kind='offer.created' AND agent_id='$($Agent2.Id)')
   AND (SELECT count(*)=2 FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND event_kind='offer.created');
"@
    if ((Invoke-Database $sql) -ne 't') { throw 'Prepared candidates did not produce exactly two scoped durable offers.' }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to run matcher QA outside the V2 local cluster.'
}
$externalBefore = Get-ExternalInventory
$dependenciesBefore = Get-Dependencies
$redisBefore = Get-RedisIdentity
$paused = $false
New-Item -ItemType Directory -Path $scratch | Out-Null
try {
    Initialize-Transport
    $certificate = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    [IO.File]::WriteAllBytes($ca,[Convert]::FromBase64String($certificate))
    $encoded = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded))
    Wait-Health platform-system 28444 -Operator
    Wait-Health platform-tenant 28443

    Write-Output "Provisioning isolated matcher QA tenants $run-a and $run-b."
    $a = New-MatcherTenant a
    $b = New-MatcherTenant b
    $blockedQueue = New-MatcherQueue $a 'blocked'
    $primary = New-MatcherQueue $a 'primary'
    $secondary = New-MatcherQueue $a 'secondary'
    $foreignQueue = New-MatcherQueue $b 'foreign'
    $oldAgent = New-MatcherAgent $a 'oldest' @($primary,$secondary)
    $newAgent = New-MatcherAgent $a 'newer' @($primary)
    $foreignAgent = New-MatcherAgent $b 'foreign' @($foreignQueue)
    foreach ($agent in @($oldAgent,$newAgent,$foreignAgent)) {
        Expect-Http (Invoke-Http /api/agent/availability @{available=$true} $agent.Cookie) @(200) 'Set exact Agent availability' | Out-Null
    }
    $blocked = New-MatcherWork $a $blockedQueue 'blocked'
    $older = New-MatcherWork $a $primary 'oldest-eligible'
    $sharedCapacity = New-MatcherWork $a $secondary 'shared-capacity'
    $newer = New-MatcherWork $a $primary 'next-eligible'
    $foreign = New-MatcherWork $b $foreignQueue 'foreign'

    Test-MatcherACL $a
    $next = @(Invoke-Calls @(
        (New-Call /api/agent/next @{} $oldAgent.Cookie)
        (New-Call /api/agent/next @{} $newAgent.Cookie)
    ))
    $offerOld = (Expect-Http $next[0] @(200) 'Concurrent Next for older Agent').work
    $offerNew = (Expect-Http $next[1] @(200) 'Concurrent Next for newer Agent').work
    if ($offerOld.id -ne $older.id -or $offerNew.id -ne $newer.id -or
        $offerOld.state -ne 'offered' -or $offerNew.state -ne 'offered' -or
        $offerOld.revision -ne 2 -or $offerNew.revision -ne 2) {
        throw 'Concurrent Redis matching did not preserve FIFO, longest idle, blocked heads and shared capacity.'
    }
    $generation = Assert-PreparedGeneration $a $older $oldAgent $newer $newAgent
    Assert-RoutingCommit $a $older $newer $blocked $sharedCapacity $oldAgent $newAgent offered
    $pendingB = (Expect-Http (Invoke-Http /api/agent -Cookie $foreignAgent.Cookie) @(200) 'Read independent B availability before outage').work
    if ($pendingB -or @(Get-MatcherGenerationKeys $b).Count) {
        throw 'Tenant A matching mutated Tenant B candidates.'
    }
    Write-Output 'Scoped Redis ACL, ten-second cache, FIFO, longest idle, shared capacity and exact durable offers passed.'

    $sameRedis = Get-RedisIdentity
    if ($sameRedis.Stateful -ne $redisBefore.Stateful -or $sameRedis.Pod -ne $redisBefore.Pod -or
        $sameRedis.PVC -ne $redisBefore.PVC -or $sameRedis.Volume -ne $redisBefore.Volume) {
        throw 'Redis identity changed before the scoped outage check.'
    }
    $paused = $true
    Invoke-Kube -n $namespace scale statefulset/redis --replicas=0
    for ($attempt=0;$attempt -lt 50;$attempt++) {
        $pods = Invoke-Kube -n $namespace get pod -l 'app.kubernetes.io/name=redis' -o json | ConvertFrom-Json
        if (!$pods.items.Count) { break }
        Start-Sleep -Milliseconds 200
    }
    if ($pods.items.Count) { throw 'The exact V2 Redis workload did not stop in time.' }

    $read = (Expect-Http (Invoke-Http /api/agent -Cookie $oldAgent.Cookie) @(200) 'Read durable existing offer without Redis').work
    if ($read.id -ne $offerOld.id -or $read.revision -ne $offerOld.revision) {
        throw 'Redis outage altered the existing committed offer.'
    }
    $accepted = (Expect-Http (Invoke-Http /api/agent/accept @{id=$read.id;revision=$read.revision} $oldAgent.Cookie) @(200) 'Existing offer advances during Redis outage').work
    if ($accepted.id -ne $older.id -or $accepted.state -ne 'active' -or $accepted.revision -ne 3) {
        throw 'Durable offer did not advance during the Redis outage.'
    }
    $retry = Invoke-Http /api/agent/next @{} $foreignAgent.Cookie
    Expect-Http $retry @(503) 'New matching fails closed and retryable while Redis is absent' | Out-Null
    if ($retry.retry -ne '1' -or $retry.value.work) { throw 'Redis outage did not return the expected Retry-After contract.' }
    $unofferedB = (Expect-Http (Invoke-Http /api/agent -Cookie $foreignAgent.Cookie) @(200) 'Read B state during Redis outage').work
    if ($unofferedB -or [int] (Invoke-Database "SELECT count(*) FROM v2_routing.outbox WHERE tenant_id='$($b.Id)' AND interaction_id='$($foreign.id)' AND event_kind='offer.created';") -ne 0) {
        throw 'Redis outage minted a false offer or durable offer event.'
    }
    Assert-RoutingCommit $a $older $newer $blocked $sharedCapacity $oldAgent $newAgent active
    if ([int] (Invoke-Database "SELECT count(*) FROM v2_routing.outbox WHERE tenant_id='$($a.Id)' AND interaction_id='$($older.id)' AND revision=3 AND agent_id='$($oldAgent.Id)' AND event_kind='offer.accepted';") -ne 1) {
        throw 'Committed acceptance during Redis outage did not advance its durable outbox.'
    }
    Write-Output 'Redis outage returned 503/Retry-After for new matching while a committed offer advanced.'
    Start-Sleep -Seconds 10
    Restore-Redis $redisBefore
    $paused = $false
    $redisAfter = Get-RedisIdentity
    if ($redisAfter.Stateful -ne $redisBefore.Stateful -or $redisAfter.Pod -eq $redisBefore.Pod -or
        $redisAfter.Image -ne $redisBefore.Image -or $redisAfter.PVC -ne $redisBefore.PVC -or $redisAfter.Volume -ne $redisBefore.Volume) {
        throw 'Scoped Redis restart, pinned image or persisted PVC identity was not proved.'
    }
    if (@(Get-MatcherGenerationKeys $a | Where-Object {$_ -eq $generation}).Count) {
        throw 'An expired previous matcher generation survived Redis recreation.'
    }
    Test-MatcherACL $a
    $fresh = (Expect-Http (Invoke-Http /api/agent/next @{} $foreignAgent.Cookie) @(200) 'New Redis generation resumes matching from PostgreSQL').work
    if ($fresh.id -ne $foreign.id -or $fresh.state -ne 'offered' -or $fresh.revision -ne 2) {
        throw 'Redis recovery did not offer the originally queued workload.'
    }
    if ([int] (Invoke-Database "SELECT count(*) FROM v2_routing.outbox WHERE tenant_id='$($b.Id)' AND interaction_id='$($foreign.id)' AND event_kind='offer.created' AND revision=2;") -ne 1) {
        throw 'Redis recovery did not record exactly one genuine offer.'
    }
    if ((Get-ExternalInventory) -ne $externalBefore -or (Get-Dependencies) -ne $dependenciesBefore) {
        throw 'V1 metadata, user kubeconfig or protected V2 dependencies changed.'
    }
    Write-Output "Redis identity and PVC, expired generations, new matchmaking, and unchanged V1/dependencies passed. Synthetic fixtures retained for $run."
} finally {
    try {
        if ($paused) { Restore-Redis $redisBefore }
    } finally {
        foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
        if (Test-Path -LiteralPath $scratch) {
            $directory = Get-Item -LiteralPath $scratch
            if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
                ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                throw 'Refusing to remove an unverified matcher QA directory.'
            }
            Remove-Item -LiteralPath $scratch -Recurse -Force
        }
    }
}
