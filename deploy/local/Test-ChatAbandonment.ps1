[CmdletBinding()]
param(
    [switch] $Browser,
    [switch] $RestartTenant,
    [string] $ExpectedDigest,
    [string] $ExpectedOriginalPodUID
)

$ErrorActionPreference = 'Stop'
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$node = (Get-Command node.exe -CommandType Application).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$run = 'chat-leave-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$transport = Join-Path $scratch 'https.js'
$ca = Join-Path $scratch 'ca.pem'
$tunnels = @{}
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=80s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes workflow QA failed for $($args[0])." }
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
    foreach ($name in @('postgres','redis','jetstream','workflow','voice-switch','history-relay','history-projector','platform-system')) {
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

function Start-Tunnel([string] $Service, [int] $Port, [int] $TargetPort = 8443) {
    if ($tunnels[$Service] -and !$tunnels[$Service].HasExited) { return }
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
    try { $listener.Start() } catch { return } finally { $listener.Stop() }
    $argsList = @('--kubeconfig',('"{0}"' -f $kubeconfig),'--context',$context,'-n',$namespace,
        'port-forward','--address','127.0.0.1',"service/$Service","${Port}:${TargetPort}")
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
const http = require('node:http')
const https = require('node:https')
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
        if (call.origin) headers.Origin = call.origin
        const req = (url.protocol === 'https:' ? https : http).request(url,{ca, method:body?'POST':'GET', headers, rejectUnauthorized:true}, response => {
            let text = ''
            response.setEncoding('utf8')
            response.on('data', part => {text += part})
            response.on('end', () => {
                let value
                try {value = JSON.parse(text)} catch {}
                resolve({status:response.statusCode,value,cookie:response.headers['set-cookie']?.[0]?.split(';')[0]})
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
    if ($LASTEXITCODE -ne 0) { throw 'Disposition Groups QA HTTPS transport failed.' }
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
    if ($LASTEXITCODE -ne 0) { throw 'Chat abandonment database verification failed.' }
    return $output
}

function Get-V2TenantPod([string] $Digest) {
    $deployment = Invoke-Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
    $pods = Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json
    $ready = @($pods.items | Where-Object { !$_.metadata.deletionTimestamp -and $_.status.containerStatuses[0].ready })
    if ($deployment.metadata.namespace -cne $namespace -or $deployment.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $deployment.spec.replicas -ne 1 -or $ready.Count -ne 1 -or
        $ready[0].metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $ready[0].metadata.ownerReferences[0].kind -cne 'ReplicaSet') {
        throw 'Could not verify the single V2 Platform tenant deployment and pod.'
    }
    $pod = $ready[0]
    $owner = Invoke-Kube -n $namespace get replicaSet $pod.metadata.ownerReferences[0].name -o json | ConvertFrom-Json
    if ($owner.metadata.ownerReferences[0].uid -cne $deployment.metadata.uid -or
        ($Digest -and $pod.status.containerStatuses[0].imageID -notmatch ([Regex]::Escape($Digest) + '$'))) {
        throw 'V2 Platform tenant pod ownership or expected image digest did not match.'
    }
    return $pod
}

function New-ChatTenant([string] $Suffix) {
    $slug = "$run-$Suffix"
    $email = 'chat-admin@example.invalid'
    $password = 'ChatQa!' + [Guid]::NewGuid().ToString('N')
    $tenant = Expect-Http (Invoke-Http /api/tenants @{slug=$slug;name="Chat QA $Suffix";email=$email;password=$password;displayName="Chat QA $Suffix"} -Operator) @(201) 'Provision synthetic chat tenant'
    $login = Invoke-Http /api/login @{tenant=$slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in tenant administrator' | Out-Null
    if (!$tenant.id -or $login.cookie -notlike '__Host-poutinev2=*') { throw 'Synthetic chat tenant or admin session is missing.' }
    $queue = Expect-Http (Invoke-Http /api/admin/queues @{name="Chat QA $Suffix"} $login.cookie) @(201) 'Configure QA chat queue'
    $agentEmail = 'chat-agent@example.invalid'
    $agentPassword = 'ChatQa!' + [Guid]::NewGuid().ToString('N')
    $agent = Expect-Http (Invoke-Http /api/admin/agents @{email=$agentEmail;displayName="Chat Agent $Suffix";password=$agentPassword} $login.cookie) @(201) 'Create synthetic chat Agent'
    Expect-Http (Invoke-Http /api/admin/members @{queueId=$queue.id;agentId=$agent.id} $login.cookie) @(200) 'Assign Agent to chat queue' | Out-Null
    $agentLogin = Invoke-Http /api/login @{tenant=$slug;email=$agentEmail;password=$agentPassword}
    Expect-Http $agentLogin @(200) 'Sign in synthetic chat Agent' | Out-Null
    return @{Id=$tenant.id;Slug=$slug;Admin=$login.cookie;Agent=$agentLogin.cookie;AgentID=$agent.id;Queue=$queue.id}
}

function New-Proof {
    $bytes = [byte[]]::new(32)
    $provider = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $provider.GetBytes($bytes) } finally { $provider.Dispose() }
    return [Convert]::ToBase64String($bytes).TrimEnd('=').Replace('+','-').Replace('/','_')
}

function New-ChatMessage([string] $Text) {
    return @{messageId=[Guid]::NewGuid().ToString();text=$Text}
}

function New-Invite($Tenant) {
    $invite = Expect-Http (Invoke-Http /api/admin/chat/invites @{queueId=$Tenant.Queue} $Tenant.Admin) @(201) 'Issue bounded synthetic chat invitation'
    $remaining = ([DateTimeOffset] $invite.expiresAt - [DateTimeOffset]::UtcNow).TotalMinutes
    if (!$invite.token -or $remaining -lt 1 -or $remaining -gt 16) { throw 'Chat invitation or expiry was out of bounds.' }
    return $invite
}

function New-StartBody($Invite, [string] $Text) {
    $body = New-ChatMessage $Text
    $body.inviteToken = $Invite.token
    $body.proof = New-Proof
    return $body
}

function Assert-ChatMessage($View, $Fixture, [string] $Author) {
    $items = @($View.messages | Where-Object id -eq $Fixture.messageId)
    if ($items.Count -ne 1 -or $items[0].text -cne $Fixture.text -or
        $items[0].author -ne $Author -or !$items[0].createdAt) {
        throw "Expected exactly one immutable $Author message with the fixture identity and display text."
    }
}

function New-Visitor($Tenant, [string] $Text) {
    $message = New-StartBody (New-Invite $Tenant) $Text
    $response = Invoke-Http /api/chat/start $message
    $view = Expect-Http $response @(201) 'Begin synthetic visitor chat'
    if ($response.cookie -notlike '__Host-poutinev2-chat=*') { throw 'Starting a chat did not issue its visitor cookie.' }
    Assert-UUID $view.threadId
    Assert-ChatMessage $view $message visitor
    return @{Thread=$view.threadId;Cookie=$response.cookie;Message=$message}
}

function Wait-ChatLink($Session) {
    for ($attempt=0;$attempt -lt 42;$attempt++) {
        $view = Expect-Http (Invoke-Http /api/chat -Cookie $Session.Cookie) @(200) 'Read the visitor link'
        if ($view.threadId -cne $Session.Thread) { throw 'Visitor proof no longer identifies the exact chat thread.' }
        if ($view.interactionId) {
            Assert-UUID $view.interactionId
            return $view.interactionId
        }
        Start-Sleep -Milliseconds 250
    }
    throw 'Normal chat intake did not link within the fixture deadline.'
}

function New-Reporter($Tenant) {
    $password = 'LeaveQa!' + [Guid]::NewGuid().ToString('N')
    $email = 'chat-report@example.invalid'
    Expect-Http (Invoke-Http /api/admin/operations/users @{role='reporting';email=$email;displayName='Synthetic Reporting';password=$password} $Tenant.Admin) @(201) 'Provision reporting fixture' | Out-Null
    $login = Invoke-Http /api/login @{tenant=$Tenant.Slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in reporting fixture' | Out-Null
    return $login.cookie
}

function Get-Report([string] $Cookie, [DateTimeOffset] $From, [DateTimeOffset] $To) {
    $start = [Uri]::EscapeDataString($From.ToUniversalTime().ToString('o'))
    $end = [Uri]::EscapeDataString($To.ToUniversalTime().ToString('o'))
    return Expect-Http (Invoke-Http "/api/reporting?from=$start&to=$end" -Cookie $Cookie) @(200) 'Read bounded abandonment count'
}

function Get-ChatOffer($Tenant, [string] $Interaction) {
    Assert-UUID $Interaction
    $snapshot = Expect-Http (Invoke-Http /api/agent/next @{} $Tenant.Agent) @(200) 'Get next routed chat offer'
    if ($snapshot.work.id -cne $Interaction -or $snapshot.work.state -cne 'offered' -or !$snapshot.work.offerExpiresAt) {
        throw 'Agent did not receive the exact synthetic chat offer.'
    }
    return $snapshot.work
}

function Assert-GuestAbandoned($View, $Session, [string] $Interaction) {
    if ($View.state -cne 'abandoned' -or $View.threadId -cne $Session.Thread -or
        ([string] $View.interactionId) -cne $Interaction -or !$View.messages.Count) {
        throw 'Guest leave did not return the expected terminal thread, routing identity and transcript.'
    }
    Assert-ChatMessage $View $Session.Message visitor
}

function Invoke-Leave($Session, [int[]] $Codes = @(200)) {
    return Expect-Http (Invoke-Http /api/chat/leave @{} $Session.Cookie) $Codes 'Visitor queue leave'
}

function Get-AgentFairness($Tenant) {
    foreach ($uid in @($Tenant.Id,$Tenant.AgentID)) { Assert-UUID $uid }
    $value = Invoke-Database "SELECT available::text||'|'||EXTRACT(epoch FROM idle_since)::text FROM v2_routing.agent_state WHERE tenant_id='$($Tenant.Id)' AND agent_id='$($Tenant.AgentID)';"
    if ($value -notmatch '^true\|[0-9]+\.[0-9]+$') { throw 'Synthetic Agent fairness state was not initialized and available.' }
    return $value
}

function Assert-AbandonmentCommit($Tenant, $Session, [string] $Interaction, [int] $Revision, [switch] $Offered) {
    foreach ($uid in @($Tenant.Id,$Tenant.Queue,$Session.Thread,$Interaction)) { Assert-UUID $uid }
    $expectedAgent = if ($Offered) { "'$($Tenant.AgentID)'::uuid" } else { 'NULL::uuid' }
    if ($Offered) { Assert-UUID $Tenant.AgentID }
    $sql = @"
BEGIN READ ONLY;
SELECT (SELECT count(*)=1 FROM v2_chat.threads WHERE tenant_id='$($Tenant.Id)' AND id='$($Session.Thread)' AND queue_id='$($Tenant.Queue)' AND interaction_id='$Interaction' AND left_at IS NOT NULL AND next_attempt_at='infinity')
   AND (SELECT count(*)=1 FROM v2_routing.interactions WHERE tenant_id='$($Tenant.Id)' AND id='$Interaction' AND external_id='chat:$($Session.Thread)' AND state='abandoned' AND revision=$Revision AND assigned_agent_id IS NULL AND offer_expires_at IS NULL)
   AND (SELECT count(*)=1 FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$Interaction' AND event_kind='interaction.abandoned' AND revision=$Revision AND agent_id IS NOT DISTINCT FROM $expectedAgent)
   AND (SELECT count(*)=$Revision FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$Interaction');
ROLLBACK;
"@
    if ((Invoke-Database $sql) -cne 't') { throw 'The routed abandonment did not atomically mark the terminal thread, release route assignment, and append exactly one event.' }
}

function Wait-ProjectedAbandonment($Tenant, [string] $Interaction, [int] $Revision) {
    for ($attempt=0;$attempt -lt 45;$attempt++) {
        $history = Expect-Http (Invoke-Http /api/admin/history -Cookie $Tenant.Admin) @(200) 'Read projected Administration History'
        $matching = @($history.events | Where-Object { $_.interactionId -ceq $Interaction -and $_.kind -ceq 'interaction.abandoned' })
        if ($matching.Count -gt 1) { throw 'History exposed multiple equivalent abandonment events.' }
        if ($matching.Count -eq 1) {
            if ($matching[0].revision -ne $Revision -or !$matching[0].occurredAt -or $matching[0].text) {
                throw 'Projected abandonment has incorrect revision, timing or payload.'
            }
            return $matching[0]
        }
        Start-Sleep -Milliseconds 300
    }
    throw 'Abandonment was not projected from the durable outbox within the fixture deadline.'
}

function Assert-SyntheticScope($Tenant, $Session) {
    foreach ($uid in @($Tenant.Id,$Tenant.Queue,$Session.Thread)) { Assert-UUID $uid }
    if ($Tenant.Slug -cnotmatch '^chat-leave-qa-[0-9a-f]{12}-[ab]$' -or $Tenant.Slug -cnotlike "$run-*") {
        throw 'Refusing a fixture-only adjustment outside the generated synthetic tenant.'
    }
}

function Park-ChatLink($Tenant, $Session, [string] $Interaction) {
    Assert-SyntheticScope $Tenant $Session
    Assert-UUID $Interaction
    $sql = @"
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('$($Tenant.Id)'::uuid::text,963634));
UPDATE v2_chat.threads AS chat SET interaction_id=NULL,next_attempt_at='infinity'
FROM v2_identity.tenants AS tenant,v2_routing.interactions AS work
WHERE tenant.id=chat.tenant_id AND tenant.slug='$($Tenant.Slug)' AND chat.tenant_id='$($Tenant.Id)'
  AND chat.id='$($Session.Thread)' AND chat.queue_id='$($Tenant.Queue)' AND chat.interaction_id='$Interaction'
  AND chat.left_at IS NULL AND work.tenant_id=chat.tenant_id AND work.id=chat.interaction_id
  AND work.external_id='chat:$($Session.Thread)' AND work.queue_id=chat.queue_id AND work.state='pending'
RETURNING chat.id;
COMMIT;
"@
    if (@(Invoke-Database $sql | Where-Object { $_ -ceq $Session.Thread }).Count -ne 1) { throw 'Could not park only the exact generated chat link.' }
}

function Get-FixtureDigest([string] $Secret) {
    if ($Secret -cnotmatch '^[A-Za-z0-9_-]{43}$') { throw 'Synthetic chat secret did not have the expected shape.' }
    $bytes = [Convert]::FromBase64String($Secret.Replace('-','+').Replace('_','/') + '=')
    $hash = [Security.Cryptography.SHA256]::Create()
    try { return ([BitConverter]::ToString($hash.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
    finally { $hash.Dispose() }
}

function New-ParkedVisitor($Tenant) {
    $invite = New-Invite $Tenant
    $parts = $invite.token -split '\.'
    if ($parts.Count -ne 2 -or $parts[0] -cne $Tenant.Id) { throw 'New invite token did not match the exact synthetic tenant.' }
    $inviteDigest = Get-FixtureDigest $parts[1]
    $proof = New-Proof
    $proofDigest = Get-FixtureDigest $proof
    $session = @{
        Thread=[Guid]::NewGuid().ToString()
        Cookie="__Host-poutinev2-chat=$($Tenant.Id).$proof"
        Message=(New-ChatMessage 'Synthetic visitor left before any routing admission.')
    }
    Assert-SyntheticScope $Tenant $session
    Assert-UUID $session.Message.messageId
    $sql = @"
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('$($Tenant.Id)'::uuid::text,963634));
WITH inserted AS (
    INSERT INTO v2_chat.threads (tenant_id,id,queue_id,invite_digest,proof_digest,expires_at,next_attempt_at)
    SELECT invite.tenant_id,'$($session.Thread)',invite.queue_id,invite.digest,decode('$proofDigest','hex'),
           clock_timestamp()+interval '8 hours','infinity'
    FROM v2_chat.invites invite JOIN v2_identity.tenants tenant ON tenant.id=invite.tenant_id
    WHERE tenant.slug='$($Tenant.Slug)' AND invite.tenant_id='$($Tenant.Id)' AND invite.queue_id='$($Tenant.Queue)'
      AND invite.digest=decode('$inviteDigest','hex') AND invite.expires_at>clock_timestamp()
    RETURNING tenant_id,id
)
INSERT INTO v2_chat.messages (tenant_id,thread_id,id,ordinal,author,body)
SELECT tenant_id,id,'$($session.Message.messageId)',1,'visitor','$($session.Message.text)' FROM inserted RETURNING thread_id;
COMMIT;
"@
    if (@(Invoke-Database $sql | Where-Object { $_ -ceq $session.Thread }).Count -ne 1) { throw 'Could not prepare the exact proof-bound unrouted fixture.' }
    $pending = Expect-Http (Invoke-Http /api/chat -Cookie $session.Cookie) @(200) 'Read synthetic unrouted thread'
    if ($pending.state -cne 'pending' -or $pending.interactionId -or $pending.threadId -cne $session.Thread) {
        throw 'The parked synthetic thread was unexpectedly routed.'
    }
    Assert-ChatMessage $pending $session.Message visitor
    return $session
}

function Test-StaleRoutingAdmission($Tenant, $Session) {
    Assert-SyntheticScope $Tenant $Session
    $delimiter = '$qa$'
    $sql = @"
BEGIN;
SELECT count(*)=1 FROM v2_chat.threads WHERE tenant_id='$($Tenant.Id)' AND id='$($Session.Thread)'
  AND queue_id='$($Tenant.Queue)' AND left_at IS NOT NULL AND interaction_id IS NULL AND next_attempt_at='infinity';
SELECT NOT EXISTS(SELECT FROM v2_routing.interactions WHERE tenant_id='$($Tenant.Id)' AND external_id='chat:$($Session.Thread)');
SET LOCAL ROLE v2_routing;
SET LOCAL app.current_tenant='$($Tenant.Id)';
DO $delimiter
DECLARE blocked boolean := false;
BEGIN
    BEGIN
        INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject)
        VALUES ('$($Tenant.Id)','$($Tenant.Queue)','chat:$($Session.Thread)','Web chat');
    EXCEPTION WHEN check_violation THEN
        blocked := SQLERRM='Chat intake is unavailable.';
    END;
    IF NOT blocked THEN RAISE EXCEPTION 'Stale pre-leave Router claim escaped the database guard.'; END IF;
END;
$delimiter;
ROLLBACK;
"@
    $checks = @(Invoke-Database $sql)
    if ($checks.Count -ne 2 -or @($checks | Where-Object { $_ -cne 't' }).Count) { throw 'Synthetic leave admitted a route from a stale Router claim.' }
}

function Expire-ChatFixture($Tenant, $Session) {
    Assert-SyntheticScope $Tenant $Session
    $sql = @"
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('$($Tenant.Id)'::uuid::text,963634));
UPDATE v2_chat.threads AS chat SET expires_at=clock_timestamp()-interval '1 second'
FROM v2_identity.tenants tenant
WHERE tenant.id=chat.tenant_id AND tenant.slug='$($Tenant.Slug)' AND chat.tenant_id='$($Tenant.Id)'
    AND chat.id='$($Session.Thread)' AND chat.queue_id='$($Tenant.Queue)' AND chat.left_at IS NOT NULL
RETURNING chat.id;
COMMIT;
"@
    if (@(Invoke-Database $sql | Where-Object { $_ -ceq $Session.Thread }).Count -ne 1) { throw 'Could not expire only the exact abandoned visitor fixture.' }
    Expect-Http (Invoke-Http /api/chat -Cookie $Session.Cookie) @(401) 'Expired visitor transcript denied' | Out-Null
    Invoke-Leave $Session @(401) | Out-Null
}

function Test-AbandonmentBrowser($Session, $OtherSession, $Tenant, $Reporter) {
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $driver = Join-Path $scratch 'browser.js'
    $config = @{
        chrome='C:/Program Files/Google/Chrome/Application/chrome.exe';leaf=$leaf;url=$tenantBase
        profile=(Join-Path $scratch 'browser-profile');visitor=$Session.Cookie;admin=$Tenant.Admin;reporter=$Reporter
        message=$Session.Message.text;thread=$Session.Thread
        otherVisitor=$OtherSession.Cookie;otherMessage=$OtherSession.Message.text
    }
    @'
const {spawn} = require('node:child_process')
const {X509Certificate, createHash} = require('node:crypto')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const {setTimeout: sleep} = require('node:timers/promises')
const input = JSON.parse(readFileSync(0,'utf8'))
const leaf = new X509Certificate(Buffer.from(input.leaf,'base64'))
const pin = createHash('sha256').update(leaf.publicKey.export({format:'der',type:'spki'})).digest('base64')
const chrome = spawn(input.chrome, [
    '--headless=new','--no-first-run','--disable-background-networking','--disable-component-update',
    '--disable-default-apps','--disable-sync','--no-proxy-server',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1',
    '--remote-debugging-port=0','--remote-debugging-address=127.0.0.1',
    '--ignore-certificate-errors-spki-list='+pin,'--user-data-dir='+input.profile,'about:blank'
], {stdio:'ignore',windowsHide:true})
let socket
async function waitFor(check, message) {
    for (let i=0;i<45;i++) {
        try {
            const result = await check()
            if (result) return result
        } catch {}
        await sleep(150)
    }
    throw new Error(message)
}
async function run() {
    const port = await waitFor(() => Number(readFileSync(join(input.profile,'DevToolsActivePort'),'utf8').split('\n')[0]),'Chrome could not start.')
    const target = await waitFor(async () => {
        const list = await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()
        return list.find(item=>item.type==='page')
    },'Chrome test tab was unavailable.')
    socket = new WebSocket(target.webSocketDebuggerUrl)
    await waitFor(() => socket.readyState===WebSocket.OPEN,'Chrome connection was unavailable.')
    let id=0
    const call = (method,params={})=>new Promise((resolve,reject)=>{
        const next=++id
        const timer=setTimeout(()=>{socket.removeEventListener('message',receive);reject(new Error('Browser command timed out.'))},3000)
        const receive=event=>{
            const reply=JSON.parse(event.data)
            if(reply.id!==next)return
            socket.removeEventListener('message',receive)
            clearTimeout(timer)
            if(reply.error)reject(new Error('Browser command failed.'))
            else resolve(reply.result)
        }
        socket.addEventListener('message',receive)
        socket.send(JSON.stringify({id:next,method,params}))
    })
    const evaluate=async expression=>{
        const reply=await call('Runtime.evaluate',{expression,returnByValue:true})
        if(reply.exceptionDetails)throw new Error('Browser evaluation failed.')
        return reply.result.value
    }
    const messageShown=(selector,text)=>evaluate('document.querySelector('+JSON.stringify(selector)+')?.innerText.includes('+JSON.stringify(text)+')')
    const cookieFor=async cookie=>{
        const [name,value]=cookie.split('=')
        await call('Network.setCookie',{name,value,url:input.url,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
    }
    const interceptLeave=()=>evaluate(`(() => {
        window.qaLeaveRequests=[];
        const original=window.fetch.bind(window);
        window.fetch=async(url,options)=>{
            const result=await original(url,options);
            if(new URL(url,location.href).pathname==="/api/chat/leave") window.qaLeaveRequests.push({body:options?.body,status:result.status});
            return result;
        };
    })()`)
    const shownReady=()=>evaluate('!document.querySelector("#chat-leave").hidden && !document.querySelector("#chat-leave").disabled')
    await cookieFor(input.visitor)
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    await call('Page.navigate',{url:input.url+'/chat'})
    await waitFor(()=>messageShown('#chat-messages',input.message),'Visitor page did not load the queued transcript.')
    await waitFor(shownReady,'Visitor could not leave the queued chat.')
    await interceptLeave()
    await cookieFor(input.otherVisitor)
    await evaluate('document.querySelector("#chat-leave").click()')
    await waitFor(()=>evaluate('window.qaLeaveRequests?.[0]?.status===409'),'A stale browser tab with a replaced visitor cookie did not receive a conflict.')
    if(!await evaluate('JSON.parse(window.qaLeaveRequests[0].body).expectedThreadId==='+JSON.stringify(input.thread))) {
        throw new Error('Stale browser action did not retain the displayed guest thread.')
    }
    await waitFor(()=>messageShown('#chat-messages',input.otherMessage),'Conflict did not refresh the current, still-open chat.')
    await waitFor(shownReady,'Conflicting leave abandoned the current other visitor chat.')
    await cookieFor(input.visitor)
    await call('Page.navigate',{url:input.url+'/chat'})
    await waitFor(()=>messageShown('#chat-messages',input.message),'Original visitor chat did not remain open after the stale request.')
    await waitFor(shownReady,'Original visitor lost the leave action after the stale request.')
    await interceptLeave()
    await evaluate('document.querySelector("#chat-leave").click()')
    await waitFor(()=>messageShown('#chat-status','You left the queue.'),'Visitor did not see terminal leave state.')
    if(!await evaluate('window.qaLeaveRequests[0].status===200 && JSON.parse(window.qaLeaveRequests[0].body).expectedThreadId==='+JSON.stringify(input.thread))) throw new Error('Browser leave did not bind the action to the displayed guest thread.')
    if(!await evaluate('document.querySelector("#chat-form").hidden && document.querySelector("#chat-leave").hidden')) throw new Error('Terminal chat retained send or leave controls.')
    if(!await messageShown('#chat-messages',input.message) || await evaluate('!!document.querySelector("#chat-messages em") || document.documentElement.scrollWidth>window.innerWidth+1')) throw new Error('Terminal transcript failed retention, plain text or narrow layout.')
    await call('Page.navigate',{url:input.url+'/chat'})
    await waitFor(()=>messageShown('#chat-status','You left the queue.'),'Visitor reload lost terminal state.')
    if(!await messageShown('#chat-messages',input.message)) throw new Error('Reload lost terminal transcript.')
    await cookieFor(input.admin)
    await call('Page.navigate',{url:input.url})
    await waitFor(()=>evaluate('!!document.querySelector("[data-section=history]") && document.querySelector("[data-section=history]").getClientRects().length'),'Admin History navigation was unavailable.')
    await evaluate('document.querySelector("[data-section=history]").click()')
    await waitFor(()=>messageShown('#admin-history','Interaction abandoned'),'Admin History did not render the abandonment label.')
    await cookieFor(input.reporter)
    await call('Page.navigate',{url:input.url})
    await waitFor(()=>evaluate('!!document.querySelector("#report-abandoned")?.textContent.trim() && Number(document.querySelector("#report-abandoned").textContent.trim())>=1'),'Reporting did not render the Abandoned KPI.')
    console.log('Chrome stale-cookie conflict, bound queued leave, read-only transcript and reload, Admin History and Reporting KPI passed.')
    await call('Browser.close').catch(()=>{})
}
run().catch(error=>{console.error(error.message);process.exitCode=1}).finally(()=>{
    if(socket?.readyState===WebSocket.OPEN)socket.close()
    if(chrome.exitCode===null)chrome.kill()
})
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $config | ConvertTo-Json -Compress | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw 'Optional browser Chat verification failed.' }
}

function Assert-BridgePermissions {
    $sql = @'
BEGIN READ ONLY;
SELECT p.prosecdef AND p.proconfig=ARRAY['search_path=pg_catalog'] AND pg_get_userbyid(p.proowner)='v2_schema_owner'
    AND has_function_privilege('v2_chat',p.oid,'EXECUTE')
    AND NOT has_function_privilege('v2_routing',p.oid,'EXECUTE')
    AND NOT has_function_privilege('v2_identity',p.oid,'EXECUTE')
    AND NOT EXISTS(SELECT FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a WHERE a.grantee=0 AND a.privilege_type='EXECUTE')
FROM pg_proc p WHERE p.oid='v2_routing.abandon_chat(uuid,uuid,uuid)'::regprocedure;
SELECT NOT has_table_privilege('v2_chat','v2_routing.interactions','INSERT,UPDATE,DELETE')
    AND NOT has_table_privilege('v2_chat','v2_routing.outbox','INSERT,UPDATE,DELETE')
    AND EXISTS(SELECT FROM pg_trigger WHERE tgname='guard_chat_enqueue' AND tgrelid='v2_routing.interactions'::regclass AND tgenabled='O');
ROLLBACK;
'@
    $result = @(Invoke-Database $sql)
    if ($result.Count -ne 2 -or @($result | Where-Object { $_ -cne 't' }).Count) { throw 'Chat routing bridge privileges or reservation guard are unexpectedly broad or absent.' }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -cne $context -or
    $configuration.clusters[0].cluster.server -cne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Refusing to run chat abandonment QA outside the V2 local cluster.'
}
if ($ExpectedDigest -cnotmatch '^sha256:[0-9a-f]{64}$') { throw 'Provide the exact V2 Platform image digest.' }
$originalPod = Get-V2TenantPod $ExpectedDigest
if ($RestartTenant -and (!$ExpectedOriginalPodUID -or $originalPod.metadata.uid -cne $ExpectedOriginalPodUID)) {
    throw 'Provide the exact independent current V2 tenant pod UID for any requested restart.'
}
$externalBefore = Get-ExternalInventory
$dependenciesBefore = Get-Dependencies
New-Item -ItemType Directory -Path $scratch | Out-Null
try {
    Initialize-Transport
    $publicCA = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    [IO.File]::WriteAllBytes($ca,[Convert]::FromBase64String($publicCA))
    $secret = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($secret))
    Wait-Health platform-system 28444 -Operator
    Wait-Health platform-tenant 28443
    Assert-BridgePermissions
    $a = New-ChatTenant a
    $b = New-ChatTenant b
    $reporterA = New-Reporter $a
    $reporterB = New-Reporter $b
    $start = [DateTimeOffset]::UtcNow.AddSeconds(-1)

    $pending = New-Visitor $a 'Synthetic queued chat remains readable.'
    $pendingID = Wait-ChatLink $pending
    $other = New-Visitor $b 'This synthetic chat belongs only to the other tenant.'
    $otherID = Wait-ChatLink $other
    Expect-Http (Invoke-Http /api/admin/interactions @{queueId=$a.Queue;externalId="chat:$($other.Thread)";subject='Web chat'} $a.Admin) @(422) 'Admin cannot forge a reserved foreign chat identity' | Out-Null
    Expect-Http (Invoke-Http /api/admin/interactions @{queueId=$a.Queue;externalId="CHAT:$($pending.Thread)";subject='Web chat'} $a.Admin) @(422) 'Admin cannot bypass reserved identity checks using case' | Out-Null
    Expect-Http (Invoke-Http /api/chat/leave @{}) @(401) 'Anonymous leave denied' | Out-Null
    Expect-Http (Invoke-Http /api/chat/leave @{} $a.Agent) @(401) 'Agent cookie cannot leave a visitor chat' | Out-Null
    Expect-Http (Invoke-Http /api/chat/leave @{threadId=$pending.Thread} $other.Cookie) @(400) 'Visitor cannot select another thread in its request' | Out-Null
    Expect-Http (Invoke-Http /api/chat/leave @{expectedThreadId=$pending.Thread} $other.Cookie) @(409) 'Displayed thread no longer matches the current other visitor cookie' | Out-Null
    $wrongOrigin = New-Call /api/chat/leave @{} $pending.Cookie
    $wrongOrigin.origin = 'https://wrong-origin.example.invalid'
    Expect-Http (Invoke-Calls @($wrongOrigin)) @(403) 'Wrong Origin cannot leave a valid visitor chat' | Out-Null
    $misbound = "__Host-poutinev2-chat=$($a.Id).$($other.Message.proof)"
    Expect-Http (Invoke-Http /api/chat/leave @{} $misbound) @(401) 'Proof from another tenant cannot leave this tenant chat' | Out-Null
    Assert-GuestAbandoned (Invoke-Leave $pending) $pending $pendingID
    Assert-GuestAbandoned (Invoke-Leave $pending) $pending $pendingID
    Assert-GuestAbandoned (Expect-Http (Invoke-Http /api/chat -Cookie $pending.Cookie) @(200) 'Read terminal transcript') $pending $pendingID
    Expect-Http (Invoke-Http /api/chat/messages (New-ChatMessage 'Never append after leave.') $pending.Cookie) @(409) 'Fresh post-leave send denied' | Out-Null
    $reread = Expect-Http (Invoke-Http /api/chat -Cookie $other.Cookie) @(200) 'Read foreign guest after rejected mutations'
    if ($reread.threadId -cne $other.Thread -or $reread.state -cne 'queued' -or $reread.interactionId -cne $otherID) { throw 'Tenant B visitor state was affected by another chat.' }
    Assert-AbandonmentCommit $a $pending $pendingID 2
    $event = Wait-ProjectedAbandonment $a $pendingID 2
    $at = [DateTimeOffset] $event.occurredAt
    if ((Get-Report $reporterA $at $at.AddSeconds(1)).abandoned -ne 1 -or
        (Get-Report $reporterA $at.AddSeconds(-1) $at).abandoned -ne 0 -or
        (Get-Report $reporterB $at $at.AddSeconds(1)).abandoned -ne 0) {
        throw 'Reporting did not use isolated inclusive-start/exclusive-end UTC counts.'
    }
    $foreignHistory = Expect-Http (Invoke-Http /api/admin/history -Cookie $b.Admin) @(200) 'Read foreign tenant History'
    if ($foreignHistory.events.interactionId -contains $pendingID) { throw 'Abandonment crossed projected tenant scope.' }

    Expect-Http (Invoke-Http /api/agent/availability @{available=$true} $a.Agent) @(200) 'Make synthetic Agent available' | Out-Null
    $offered = New-Visitor $a 'Synthetic caller left an outstanding offer.'
    $offeredID = Wait-ChatLink $offered
    $offer = Get-ChatOffer $a $offeredID
    $fairness = Get-AgentFairness $a
    Assert-GuestAbandoned (Invoke-Leave $offered) $offered $offeredID
    Assert-GuestAbandoned (Invoke-Leave $offered) $offered $offeredID
    Expect-Http (Invoke-Http /api/agent/accept @{id=$offer.id;revision=$offer.revision} $a.Agent) @(404,409) 'Stale accept after leave denied' | Out-Null
    $available = Expect-Http (Invoke-Http /api/agent -Cookie $a.Agent) @(200) 'Read Agent capacity after removal'
    if ($available.work -or !$available.available -or (Get-AgentFairness $a) -cne $fairness) {
        throw 'Offered abandonment changed available/idle fairness or did not release Agent capacity.'
    }
    Assert-AbandonmentCommit $a $offered $offeredID 3 -Offered
    Wait-ProjectedAbandonment $a $offeredID 3 | Out-Null

    $accepted = New-Visitor $a 'Synthetic accepted chat must remain open.'
    $acceptedID = Wait-ChatLink $accepted
    $acceptOffer = Get-ChatOffer $a $acceptedID
    $active = (Expect-Http (Invoke-Http /api/agent/accept @{id=$acceptOffer.id;revision=$acceptOffer.revision} $a.Agent) @(200) 'Accept before visitor leave').work
    Invoke-Leave $accepted @(409) | Out-Null
    $activeMessage = New-ChatMessage 'Agent accepted. Visitor can still write.'
    $activeView = Expect-Http (Invoke-Http /api/chat/messages $activeMessage $accepted.Cookie) @(200) 'Visitor can still send after refused active leave'
    Assert-ChatMessage $activeView $activeMessage visitor
    $wrap = (Expect-Http (Invoke-Http /api/agent/wrap @{id=$active.id;revision=$active.revision} $a.Agent) @(200) 'Route enters wrap-up').work
    Invoke-Leave $accepted @(409) | Out-Null
    Expect-Http (Invoke-Http /api/agent/complete @{id=$wrap.id;revision=$wrap.revision} $a.Agent) @(200) 'Normally complete accepted interaction' | Out-Null
    Invoke-Leave $accepted @(409) | Out-Null
    $completed = Expect-Http (Invoke-Http /api/chat -Cookie $accepted.Cookie) @(200) 'Read normally completed chat'
    if ($completed.state -cne 'completed') { throw 'Refused leave changed an accepted chat.' }
    Assert-ChatMessage $completed $activeMessage visitor

    $racing = New-Visitor $a 'Synthetic accept versus leave race.'
    $racingID = Wait-ChatLink $racing
    $raceOffer = Get-ChatOffer $a $racingID
    $race = Invoke-Calls @(
        (New-Call /api/chat/leave @{} $racing.Cookie),
        (New-Call /api/agent/accept @{id=$raceOffer.id;revision=$raceOffer.revision} $a.Agent)
    )
    if ($race[0].status -eq 200 -and $race[1].status -in @(404,409)) {
        Assert-GuestAbandoned $race[0].value $racing $racingID
        Assert-AbandonmentCommit $a $racing $racingID 3 -Offered
        Wait-ProjectedAbandonment $a $racingID 3 | Out-Null
        $racingAbandoned = 1
    } elseif ($race[0].status -eq 409 -and $race[1].status -eq 200) {
        $raceActive = $race[1].value.work
        if ($raceActive.id -cne $racingID -or $raceActive.state -cne 'active') { throw 'Winning concurrent accept did not activate the correct work.' }
        $raceWrap = (Expect-Http (Invoke-Http /api/agent/wrap @{id=$raceActive.id;revision=$raceActive.revision} $a.Agent) @(200) 'Wrap concurrent accepted chat').work
        Expect-Http (Invoke-Http /api/agent/complete @{id=$raceWrap.id;revision=$raceWrap.revision} $a.Agent) @(200) 'Complete concurrent accepted chat' | Out-Null
        $racingAbandoned = 0
    } else { throw "Accept/leave did not serialize: HTTP $($race[0].status), $($race[1].status)." }

    $gap = New-Visitor $a 'Leave resolves an admitted but unlinked synthetic chat.'
    $gapID = Wait-ChatLink $gap
    Park-ChatLink $a $gap $gapID
    $unlinked = Expect-Http (Invoke-Http /api/chat -Cookie $gap.Cookie) @(200) 'Read visitor during synthetic link gap'
    if ($unlinked.interactionId -or $unlinked.state -cne 'pending') { throw 'Did not reproduce the parked link gap.' }
    Assert-GuestAbandoned (Invoke-Leave $gap) $gap $gapID
    Assert-AbandonmentCommit $a $gap $gapID 2
    Wait-ProjectedAbandonment $a $gapID 2 | Out-Null

    $parked = New-ParkedVisitor $a
    Assert-GuestAbandoned (Invoke-Leave $parked) $parked ''
    Assert-GuestAbandoned (Invoke-Leave $parked) $parked ''
    Test-StaleRoutingAdmission $a $parked
    Expire-ChatFixture $a $parked
    $expectedAbandoned = 3 + $racingAbandoned
    if ($Browser) {
        $ui = New-Visitor $a 'Browser terminal transcript renders literal <em>markup</em>.'
        $uiID = Wait-ChatLink $ui
        Test-AbandonmentBrowser $ui $other $a $reporterA
        Assert-AbandonmentCommit $a $ui $uiID 2
        Wait-ProjectedAbandonment $a $uiID 2 | Out-Null
        $expectedAbandoned++
    }
    $report = Get-Report $reporterA $start ([DateTimeOffset]::UtcNow.AddSeconds(1))
    if ($report.abandoned -ne $expectedAbandoned -or (Get-Report $reporterB $start ([DateTimeOffset]::UtcNow.AddSeconds(1))).abandoned -ne 0) {
        throw 'Historical abandonment counts duplicated a replay, included an unadmitted visitor, or crossed tenants.'
    }
    Write-Output 'Queued and offered leave, active protections, race, link gap, stale SQL relay, cookie expiry and projected UTC reporting passed.'

    if ($RestartTenant) {
        $currentPod = Get-V2TenantPod $ExpectedDigest
        if ($currentPod.metadata.uid -cne $originalPod.metadata.uid) { throw 'The exact V2 tenant pod changed before the requested restart.' }
        Write-Output "Restarting exact V2 Platform tenant deployment with original pod $($originalPod.metadata.uid)."
        Stop-Tunnel platform-tenant
        Invoke-Kube -n $namespace rollout restart deployment/platform-tenant | Out-Null
        Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=85s | Out-Null
        $replacement = Get-V2TenantPod $ExpectedDigest
        if ($replacement.metadata.uid -ceq $originalPod.metadata.uid -or
            $replacement.status.containerStatuses[0].imageID -cne $originalPod.status.containerStatuses[0].imageID) { throw 'Tenant deployment restart did not replace exactly its V2 image pod.' }
        Wait-Health platform-tenant 28443
        Assert-GuestAbandoned (Invoke-Leave $pending) $pending $pendingID
        Assert-AbandonmentCommit $a $pending $pendingID 2
        Wait-ProjectedAbandonment $a $pendingID 2 | Out-Null
        if ((Get-Report $reporterA $start ([DateTimeOffset]::UtcNow.AddSeconds(1))).abandoned -ne $expectedAbandoned) {
            throw 'Reporting changed after the authorized V2 tenant restart.'
        }
        Invoke-Leave $parked @(401) | Out-Null
        Write-Output "Verified tenant replacement $($replacement.metadata.uid) and durable scoped abandonment replay."
    }
    if ((Get-ExternalInventory) -cne $externalBefore -or (Get-Dependencies) -cne $dependenciesBefore) {
        throw 'V1 metadata, default kubeconfig or protected V2 dependencies changed during abandonment verification.'
    }
    Write-Output "Chat abandonment QA passed. Protected inventory matched. Synthetic tenants retained in $($a.Slug) and $($b.Slug)."
} finally {
    foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $directory = Get-Item -LiteralPath $scratch
        if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified chat abandonment QA directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}
