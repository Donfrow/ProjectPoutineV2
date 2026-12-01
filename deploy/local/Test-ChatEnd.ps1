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
$run = 'chat-end-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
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
    if ($LASTEXITCODE -ne 0) { throw 'Chat End database verification failed.' }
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

function Get-AgentFairness($Tenant) {
    foreach ($uid in @($Tenant.Id,$Tenant.AgentID)) { Assert-UUID $uid }
    $value = Invoke-Database "SELECT available::text||'|'||EXTRACT(epoch FROM idle_since)::text FROM v2_routing.agent_state WHERE tenant_id='$($Tenant.Id)' AND agent_id='$($Tenant.AgentID)';"
    if ($value -notmatch '^true\|[0-9]+\.[0-9]+$') { throw 'Synthetic Agent fairness state was not initialized and available.' }
    return $value
}

function Assert-SyntheticScope($Tenant, $Session) {
    foreach ($uid in @($Tenant.Id,$Tenant.Queue,$Session.Thread)) { Assert-UUID $uid }
    if ($Tenant.Slug -cnotmatch '^chat-end-qa-[0-9a-f]{12}-[ab]$' -or $Tenant.Slug -cnotlike "$run-*") {
        throw 'Refusing a fixture-only adjustment outside the generated synthetic tenant.'
    }
}

function New-QualityUser($Tenant) {
    $password = 'EndQa!' + [Guid]::NewGuid().ToString('N')
    $email = 'chat-quality@example.invalid'
    Expect-Http (Invoke-Http /api/admin/operations/users @{role='quality';email=$email;displayName='Synthetic Quality';password=$password} $Tenant.Admin) @(201) 'Provision Quality fixture' | Out-Null
    $login = Invoke-Http /api/login @{tenant=$Tenant.Slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in Quality fixture' | Out-Null
    return $login.cookie
}

function Resolve-ActiveChat($Tenant, [string] $Interaction) {
    $offer = Get-ChatOffer $Tenant $Interaction
    $active = (Expect-Http (Invoke-Http /api/agent/accept @{id=$offer.id;revision=$offer.revision} $Tenant.Agent) @(200) 'Accept exact synthetic chat offer').work
    if ($active.id -cne $Interaction -or $active.state -cne 'active' -or $active.revision -ne 3) {
        throw 'The fixture did not become an active assigned chat.'
    }
    return $active
}

function Invoke-End($Session, [int[]] $Codes = @(200)) {
    return Expect-Http (Invoke-Http /api/chat/end @{expectedThreadId=$Session.Thread} $Session.Cookie) $Codes 'Visitor End'
}

function Assert-ChatState($View, $Session, [string] $WorkID, [string] $State) {
    if ($View.state -cne $State -or $View.threadId -cne $Session.Thread -or $View.interactionId -cne $WorkID) {
        throw "Expected exact visitor state $State and its canonical routing identity."
    }
    Assert-ChatMessage $View $Session.Message visitor
}

function Get-GuestView($Session) {
    return Expect-Http (Invoke-Http /api/chat -Cookie $Session.Cookie) @(200) 'Read visitor transcript'
}

function Get-AgentWrap($Tenant, [string] $WorkID) {
    $snapshot = Expect-Http (Invoke-Http /api/agent -Cookie $Tenant.Agent) @(200) 'Read assigned Agent wrap-up'
    if ($snapshot.work.id -cne $WorkID -or $snapshot.work.state -cne 'wrap_up' -or $snapshot.work.revision -ne 4 -or
        ($snapshot.dispositions.id -join '|') -cne 'closed-chat') {
        throw 'Visitor End did not preserve Agent ownership, revision or queue-specific dispositions.'
    }
    return $snapshot.work
}

function Complete-WithDisposition($Tenant, $Wrap) {
    $completed = Expect-Http (Invoke-Http /api/agent/complete @{
        id=$Wrap.id;revision=$Wrap.revision;requestId=[Guid]::NewGuid().ToString();dispositionId='closed-chat'
    } $Tenant.Agent) @(200) 'Complete and select the permitted wrap-up disposition'
    if ($completed.work) { throw 'Work remained assigned after completion.' }
}

function Assert-PersistedWrap($Tenant, $Session, [string] $WorkID, [bool] $VisitorEnded, [bool] $Linked, [switch] $Completed) {
    foreach ($uid in @($Tenant.Id,$Tenant.Queue,$Tenant.AgentID,$Session.Thread,$WorkID)) { Assert-UUID $uid }
    $endedColumn = if ($VisitorEnded) { 'IS NOT NULL' } else { 'IS NULL' }
    $linkPredicate = if ($Linked) { "interaction_id='$WorkID'" } else { 'interaction_id IS NULL' }
    $state = if ($Completed) { 'completed' } else { 'wrap_up' }
    $revision = if ($Completed) { 5 } else { 4 }
    $sql = @"
BEGIN READ ONLY;
SELECT (SELECT count(*)=1 FROM v2_chat.threads WHERE tenant_id='$($Tenant.Id)' AND id='$($Session.Thread)' AND queue_id='$($Tenant.Queue)' AND $linkPredicate AND visitor_ended_at $endedColumn AND left_at IS NULL)
   AND (SELECT count(*)=1 FROM v2_routing.interactions WHERE tenant_id='$($Tenant.Id)' AND id='$WorkID' AND external_id='chat:$($Session.Thread)' AND state='$state' AND revision=$revision AND assigned_agent_id='$($Tenant.AgentID)' AND offer_expires_at IS NULL)
   AND (SELECT count(*)=1 FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$WorkID' AND event_kind='interaction.wrap_up' AND revision=4 AND agent_id='$($Tenant.AgentID)')
   AND (SELECT count(*)=$revision FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$WorkID')
   AND NOT EXISTS (SELECT FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$WorkID' AND event_kind IN ('interaction.abandoned','chat.ended'));
ROLLBACK;
"@
    if ((Invoke-Database $sql) -cne 't') { throw 'Wrap, real visitor End receipt and canonical single outbox transition did not match.' }
}

function Wait-ProjectedEvent($Tenant, [string] $WorkID, [string] $Kind, [int] $Revision) {
    for ($attempt=0;$attempt -lt 45;$attempt++) {
        $history = Expect-Http (Invoke-Http /api/admin/history -Cookie $Tenant.Admin) @(200) 'Read projected Administration History'
        $matching = @($history.events | Where-Object { $_.interactionId -ceq $WorkID -and $_.kind -ceq $Kind })
        if ($matching.Count -gt 1) { throw 'History contains duplicate routing transitions.' }
        if ($matching.Count -eq 1) {
            if ($matching[0].revision -ne $Revision -or !$matching[0].occurredAt -or $matching[0].text) { throw 'History routing projection was malformed.' }
            return $matching[0]
        }
        Start-Sleep -Milliseconds 300
    }
    throw "History did not project $Kind within the fixture deadline."
}

function Park-ActiveChatLink($Tenant, $Session, [string] $WorkID) {
    Assert-SyntheticScope $Tenant $Session
    Assert-UUID $WorkID
    $sql = @"
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('$($Tenant.Id)'::uuid::text,963634));
UPDATE v2_chat.threads AS chat SET interaction_id=NULL,next_attempt_at='infinity'
FROM v2_identity.tenants AS tenant,v2_routing.interactions AS work
WHERE tenant.id=chat.tenant_id AND tenant.slug='$($Tenant.Slug)' AND chat.tenant_id='$($Tenant.Id)'
  AND chat.id='$($Session.Thread)' AND chat.queue_id='$($Tenant.Queue)' AND chat.interaction_id='$WorkID'
  AND chat.left_at IS NULL AND chat.visitor_ended_at IS NULL AND work.tenant_id=chat.tenant_id AND work.id=chat.interaction_id
  AND work.external_id='chat:$($Session.Thread)' AND work.queue_id=chat.queue_id AND work.state='active'
RETURNING chat.id;
COMMIT;
"@
    if (@(Invoke-Database $sql | Where-Object { $_ -ceq $Session.Thread }).Count -ne 1) { throw 'Could not park only the exact generated chat link.' }
}

function Test-LegacyMessageGuard($Tenant, $Session, [string] $WorkID) {
    Assert-SyntheticScope $Tenant $Session
    Assert-UUID $WorkID
    $newMessage = [Guid]::NewGuid().ToString()
    $delimiter = '$qa$'
    $sql = @"
BEGIN;
SELECT count(*)=1 FROM v2_chat.threads t JOIN v2_routing.interactions i ON
 (i.tenant_id,i.queue_id,i.external_id)=(t.tenant_id,t.queue_id,'chat:'||t.id::text)
 WHERE t.tenant_id='$($Tenant.Id)' AND t.id='$($Session.Thread)' AND i.id='$WorkID' AND i.state='wrap_up'
 AND t.interaction_id IS NULL AND t.visitor_ended_at IS NULL;
SET LOCAL ROLE v2_chat;
SET LOCAL app.current_tenant='$($Tenant.Id)';
DO $delimiter
DECLARE blocked boolean := false;
BEGIN
    BEGIN
        INSERT INTO v2_chat.messages (tenant_id,thread_id,id,ordinal,author,body)
        VALUES ('$($Tenant.Id)','$($Session.Thread)','$newMessage',200,'visitor','Synthetic stale listener should be fenced');
    EXCEPTION WHEN check_violation THEN
        blocked := SQLERRM='The chat is closed for new messages.';
    END;
    IF NOT blocked THEN RAISE EXCEPTION 'Stale runtime write escaped the database guard.'; END IF;
END;
$delimiter;
ROLLBACK;
"@
    if ((Invoke-Database $sql) -cne 't') { throw 'Old chat-role insert was not fenced on an unlinked Agent-wrapped thread.' }
}

function Assert-EndBridgePermissions {
    $sql = @'
BEGIN READ ONLY;
SELECT p.prosecdef AND p.proconfig=ARRAY['search_path=pg_catalog'] AND pg_get_userbyid(p.proowner)='v2_schema_owner'
    AND has_function_privilege('v2_chat',p.oid,'EXECUTE')
    AND NOT has_function_privilege('v2_routing',p.oid,'EXECUTE')
    AND NOT has_function_privilege('v2_identity',p.oid,'EXECUTE')
    AND NOT EXISTS(SELECT FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a WHERE a.grantee=0 AND a.privilege_type='EXECUTE')
FROM pg_proc p WHERE p.oid='v2_routing.end_chat(uuid,uuid,uuid)'::regprocedure;
SELECT NOT has_table_privilege('v2_chat','v2_routing.interactions','INSERT,UPDATE,DELETE')
    AND NOT has_table_privilege('v2_chat','v2_routing.outbox','INSERT,UPDATE,DELETE')
    AND EXISTS(SELECT FROM pg_trigger WHERE tgname='guard_left_thread_message' AND tgrelid='v2_chat.messages'::regclass AND tgenabled='O');
ROLLBACK;
'@
    $result = @(Invoke-Database $sql)
    if ($result.Count -ne 2 -or @($result | Where-Object { $_ -cne 't' }).Count) { throw 'Chat End bridge or old-message guard has incorrect database ownership or permissions.' }
}

function Test-ChatEndBrowser($Session, $OtherSession, $Tenant) {
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $driver = Join-Path $scratch 'browser.js'
    $config = @{
        chrome='C:/Program Files/Google/Chrome/Application/chrome.exe';leaf=$leaf;url=$tenantBase
        profile=(Join-Path $scratch 'browser-profile');visitor=$Session.Cookie;admin=$Tenant.Admin;agent=$Tenant.Agent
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
    const interceptEnd=()=>evaluate(`(() => {
        window.qaEndRequests=[];
        const original=window.fetch.bind(window);
        window.fetch=async(url,options)=>{
            const result=await original(url,options);
            if(new URL(url,location.href).pathname==="/api/chat/end") window.qaEndRequests.push({body:options?.body,status:result.status});
            return result;
        };
    })()`)
    const shownReady=()=>evaluate('!document.querySelector("#chat-end").hidden && !document.querySelector("#chat-end").disabled')
    await cookieFor(input.visitor)
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    await call('Page.navigate',{url:input.url+'/chat'})
    await waitFor(()=>messageShown('#chat-messages',input.message),'Visitor page did not load the active transcript.')
    await waitFor(shownReady,'Visitor could not end the active chat.')
    await interceptEnd()
    await cookieFor(input.otherVisitor)
    await evaluate('document.querySelector("#chat-end").click()')
    await waitFor(()=>evaluate('window.qaEndRequests?.[0]?.status===409'),'A stale browser tab with a replaced visitor cookie did not receive a conflict.')
    if(!await evaluate('JSON.parse(window.qaEndRequests[0].body).expectedThreadId==='+JSON.stringify(input.thread))) {
        throw new Error('Stale browser action did not retain the displayed guest thread.')
    }
    await waitFor(()=>messageShown('#chat-messages',input.otherMessage),'Conflict did not refresh the current, still-open chat.')
    await waitFor(shownReady,'Conflicting End changed the current other visitor chat.')
    await cookieFor(input.visitor)
    await call('Page.navigate',{url:input.url+'/chat'})
    await waitFor(()=>messageShown('#chat-messages',input.message),'Original visitor chat did not remain open after the stale request.')
    await waitFor(shownReady,'Original visitor lost the End action after the stale request.')
    await interceptEnd()
    await evaluate('document.querySelector("#chat-end").click()')
    await waitFor(()=>messageShown('#chat-status','This conversation has ended.'),'Visitor did not see read-only post-End state.')
    if(!await evaluate('window.qaEndRequests[0].status===200 && JSON.parse(window.qaEndRequests[0].body).expectedThreadId==='+JSON.stringify(input.thread))) throw new Error('Browser End did not bind the action to the displayed guest thread.')
    if(!await evaluate('document.querySelector("#chat-form").hidden && document.querySelector("#chat-end").hidden')) throw new Error('Ended chat retained send or End controls.')
    if(!await messageShown('#chat-messages',input.message) || await evaluate('!!document.querySelector("#chat-messages em") || document.documentElement.scrollWidth>window.innerWidth+1')) throw new Error('Terminal transcript failed retention, plain text or narrow layout.')
    await call('Page.navigate',{url:input.url+'/chat'})
    await waitFor(()=>messageShown('#chat-status','This conversation has ended.'),'Visitor reload lost the post-End state.')
    if(!await messageShown('#chat-messages',input.message)) throw new Error('Reload lost terminal transcript.')
    await cookieFor(input.agent)
    await call('Page.navigate',{url:input.url})
    await waitFor(()=>messageShown('#work-state','Wrap-up'),'Assigned Agent did not retain the wrapped interaction.')
    await waitFor(()=>evaluate('!document.querySelector("#work-disposition-field").hidden && Array.from(document.querySelector("#work-disposition").options).some(x=>x.value==="closed-chat") && !document.querySelector("#work-actions [data-action=complete]").disabled'),'Agent could not select their authorized wrap-up disposition.')
    await evaluate('(() => {const picker=document.querySelector("#work-disposition");picker.value="closed-chat";picker.dispatchEvent(new Event("change",{bubbles:true}));document.querySelector("#work-actions [data-action=complete]").click()})()')
    await waitFor(()=>messageShown('#work-empty','There is no assigned interaction.'),'Agent could not complete the visitor-ended chat.')
    await cookieFor(input.admin)
    await call('Page.navigate',{url:input.url})
    await waitFor(()=>evaluate('!!document.querySelector("[data-section=history]") && document.querySelector("[data-section=history]").getClientRects().length'),'Admin History navigation was unavailable.')
    await evaluate('document.querySelector("[data-section=history]").click()')
    await waitFor(()=>messageShown('#admin-history','Wrap-up started'),'Admin History did not render the existing wrap-up event.')
    console.log('Chrome stale-cookie conflict, bound End, read-only transcript and reload, scoped Agent disposition, and existing History passed.')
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

function Assert-CompletedEvidence($Tenant, $Session, [string] $WorkID, [string] $QualityCookie) {
    $snapshot = Expect-Http (Invoke-Http /api/admin -Cookie $Tenant.Admin) @(200) 'Read recorded chat disposition as Admin'
    $work = @($snapshot.interactions | Where-Object id -CEQ $WorkID)
    if ($work.Count -ne 1 -or $work[0].state -cne 'completed' -or $work[0].disposition.id -cne 'closed-chat') {
        throw 'Completed chat did not preserve the selected queue disposition.'
    }
    $items = Expect-Http (Invoke-Http /api/quality -Cookie $QualityCookie) @(200) 'Read Quality completed chat queue'
    if (@($items.items | Where-Object interactionId -CEQ $WorkID).Count -ne 1) { throw 'A visitor-ended completed chat was missing from Quality.' }
    $evidence = Expect-Http (Invoke-Http "/api/quality/evidence/$WorkID" -Cookie $QualityCookie) @(200) 'Read completed chat evidence in Quality'
    if ($evidence.interactionId -cne $WorkID) { throw 'Quality did not return the exact completed chat.' }
    Assert-ChatMessage $evidence $Session.Message visitor
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -cne $context -or
    $configuration.clusters[0].cluster.server -cne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Refusing to run Chat End QA outside the V2 local cluster.'
}
if ($ExpectedDigest -cnotmatch '^sha256:[0-9a-f]{64}$') { throw 'Provide the exact V2 Platform image digest.' }
$originalPod = Get-V2TenantPod $ExpectedDigest
if ($RestartTenant -and (!$ExpectedOriginalPodUID -or $originalPod.metadata.uid -cne $ExpectedOriginalPodUID)) {
    throw 'Provide the exact independently verified V2 tenant pod UID for any requested restart.'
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
    Assert-EndBridgePermissions
    $a = New-ChatTenant a
    $b = New-ChatTenant b
    $reporterA = New-Reporter $a
    $reporterB = New-Reporter $b
    $qualityA = New-QualityUser $a
    foreach ($tenant in @($a,$b)) {
        Expect-Http (Invoke-Http /api/agent/availability @{available=$true} $tenant.Agent) @(200) 'Agent enters availability' | Out-Null
    }
    Expect-Http (Invoke-Http /api/admin/dispositions @{id='closed-chat';label='Closed by contact'} $a.Admin) @(201) 'Create scoped completion code' | Out-Null
    Expect-Http (Invoke-Http /api/admin/dispositions @{id='out-of-scope';label='Unrelated code'} $a.Admin) @(201) 'Create unrelated completion code' | Out-Null
    $group = Expect-Http (Invoke-Http /api/admin/disposition-groups @{name='Chat completion';memberIds=@('closed-chat')} $a.Admin) @(201) 'Create one-code disposition group'
    Expect-Http (Invoke-Http "/api/admin/queues/$($a.Queue)/disposition-groups" @{expectedGroupIds=@();groupIds=@($group.id)} $a.Admin) @(200) 'Scope the group to the chat queue' | Out-Null

    $primary = New-Visitor $a 'Synthetic active chat ended by the visitor.'
    $primaryID = Wait-ChatLink $primary
    $other = New-Visitor $b 'Other tenant synthetic active chat in the same browser origin.'
    $otherID = Wait-ChatLink $other
    $otherActive = Resolve-ActiveChat $b $otherID
    Invoke-End $primary @(409) | Out-Null
    Expect-Http (Invoke-Http /api/chat/end @{expectedThreadId=$primary.Thread}) @(401) 'Anonymous End denied' | Out-Null
    Expect-Http (Invoke-Http /api/chat/end @{expectedThreadId=$primary.Thread} $a.Agent) @(401) 'Agent cookie cannot End as visitor' | Out-Null
    Expect-Http (Invoke-Http /api/chat/end @{} $primary.Cookie) @(422) 'Required expected thread absent' | Out-Null
    Expect-Http (Invoke-Http /api/chat/end @{expectedThreadId='not-a-thread'} $primary.Cookie) @(422) 'Malformed expected thread denied' | Out-Null
    Expect-Http (Invoke-Http /api/chat/end @{expectedThreadId=$primary.Thread} $other.Cookie) @(409) 'Other active cookie cannot End displayed thread' | Out-Null
    $wrongOrigin = New-Call /api/chat/end @{expectedThreadId=$primary.Thread} $primary.Cookie
    $wrongOrigin.origin = 'https://wrong-origin.example.invalid'
    Expect-Http (Invoke-Calls @($wrongOrigin)) @(403) 'Foreign Origin denied' | Out-Null
    $misbound = "__Host-poutinev2-chat=$($a.Id).$($other.Message.proof)"
    Expect-Http (Invoke-Http /api/chat/end @{expectedThreadId=$primary.Thread} $misbound) @(401) 'Cross-tenant proof denied' | Out-Null
    $offer = Get-ChatOffer $a $primaryID
    Invoke-End $primary @(409) | Out-Null
    $active = (Expect-Http (Invoke-Http /api/agent/accept @{id=$offer.id;revision=$offer.revision} $a.Agent) @(200) 'Accept exact primary chat').work
    $fairness = Get-AgentFairness $a
    Assert-ChatState (Get-GuestView $primary) $primary $primaryID active
    Assert-ChatState (Get-GuestView $other) $other $otherID active
    $priorMessage = New-ChatMessage 'Synthetic content committed before the End.'
    $before = Expect-Http (Invoke-Http /api/chat/messages $priorMessage $primary.Cookie) @(200) 'Visitor can write before End'
    Assert-ChatMessage $before $priorMessage visitor
    $responses = Invoke-Calls @(
        (New-Call /api/chat/end @{expectedThreadId=$primary.Thread} $primary.Cookie),
        (New-Call /api/chat/end @{expectedThreadId=$primary.Thread} $primary.Cookie)
    )
    foreach ($response in $responses) {
        $ended = Expect-Http $response @(200) 'Concurrent exact visitor End';
        Assert-ChatState $ended $primary $primaryID wrap_up
        Assert-ChatMessage $ended $priorMessage visitor
    }
    if ((Get-AgentFairness $a) -cne $fairness) { throw 'End altered Agent availability or idle fairness.' }
    Expect-Http (Invoke-Http /api/agent/wrap @{id=$active.id;revision=$active.revision} $a.Agent) @(409) 'Agent stale wrap denied after visitor won' | Out-Null
    Expect-Http (Invoke-Http /api/chat/messages (New-ChatMessage 'Never append after End.') $primary.Cookie) @(409) 'New guest write after End denied' | Out-Null
    Expect-Http (Invoke-Http "/api/agent/chat/$primaryID/messages" (New-ChatMessage 'Agent must not write after End.') $a.Agent) @(404) 'Agent cannot write to wrapping chat' | Out-Null
    $seal = Expect-Http (Invoke-Http /api/chat/messages $priorMessage $primary.Cookie) @(200) 'Exact prior visitor message may confirm after End'
    Assert-ChatState $seal $primary $primaryID wrap_up
    Assert-ChatMessage $seal $priorMessage visitor
    Assert-PersistedWrap $a $primary $primaryID $true $true
    $wrap = Get-AgentWrap $a $primaryID
    $assigned = Expect-Http (Invoke-Http /api/agent/next @{} $a.Agent) @(200) 'Agent slot remains reserved during wrap-up'
    if ($assigned.work.id -cne $wrap.id -or $assigned.work.revision -ne $wrap.revision) { throw 'Visitor End prematurely released Agent capacity.' }
    $wrapHistory = Wait-ProjectedEvent $a $primaryID 'interaction.wrap_up' 4
    Expect-Http (Invoke-Http /api/agent/complete @{id=$wrap.id;revision=$wrap.revision;requestId=[Guid]::NewGuid().ToString();dispositionId='out-of-scope'} $a.Agent) @(409) 'Visitor-ended chat still rejects an out-of-group disposition' | Out-Null
    Complete-WithDisposition $a $wrap
    Assert-ChatState (Invoke-End $primary) $primary $primaryID completed
    Assert-PersistedWrap $a $primary $primaryID $true $true -Completed
    Assert-CompletedEvidence $a $primary $primaryID $qualityA
    $completeHistory = Wait-ProjectedEvent $a $primaryID 'interaction.completed' 5
    $completedAt = [DateTimeOffset] $completeHistory.occurredAt
    $wrappedAt = [DateTimeOffset] $wrapHistory.occurredAt
    $report = Get-Report $reporterA $completedAt $completedAt.AddSeconds(1)
    $unrelated = Get-Report $reporterB $completedAt $completedAt.AddSeconds(1)
    $excluded = Get-Report $reporterA $wrappedAt $completedAt
    $expectedDuration = ($completedAt - $wrappedAt).TotalSeconds
    if ($report.completed -ne 1 -or $report.abandoned -ne 0 -or $report.wrapUp.measured -ne 1 -or
        [Math]::Abs([double] $report.wrapUp.averageSeconds - $expectedDuration) -gt 0.002 -or
        $excluded.completed -ne 0 -or $unrelated.completed -ne 0 -or $unrelated.abandoned -ne 0) {
        throw 'Existing Reporting cohort, scope or wrap duration changed after visitor End.'
    }

    $gap = New-Visitor $a 'Visitor End resolves the exact canonical source during a link gap.'
    $gapID = Wait-ChatLink $gap
    Resolve-ActiveChat $a $gapID | Out-Null
    Park-ActiveChatLink $a $gap $gapID
    Assert-ChatState (Get-GuestView $gap) $gap $gapID active
    $gapMessage = New-ChatMessage 'Canonical active chat permits this unlinked visitor write.'
    Assert-ChatMessage (Expect-Http (Invoke-Http /api/chat/messages $gapMessage $gap.Cookie) @(200) 'Allow message on canonical unlinked active route') $gapMessage visitor
    Assert-ChatState (Invoke-End $gap) $gap $gapID wrap_up
    Assert-PersistedWrap $a $gap $gapID $true $true
    Complete-WithDisposition $a (Get-AgentWrap $a $gapID)
    Assert-ChatState (Invoke-End $gap) $gap $gapID completed

    $agentFirst = New-Visitor $a 'The Agent wraps first during an unlinked source gap.'
    $agentFirstID = Wait-ChatLink $agentFirst
    $firstActive = Resolve-ActiveChat $a $agentFirstID
    Park-ActiveChatLink $a $agentFirst $agentFirstID
    Expect-Http (Invoke-Http /api/agent/wrap @{id=$firstActive.id;revision=$firstActive.revision} $a.Agent) @(200) 'Agent first wrap with unlinked chat' | Out-Null
    Assert-ChatState (Get-GuestView $agentFirst) $agentFirst $agentFirstID wrap_up
    Invoke-End $agentFirst @(409) | Out-Null
    Expect-Http (Invoke-Http /api/chat/messages (New-ChatMessage 'New message must remain blocked.') $agentFirst.Cookie) @(409) 'Guest write against Agent-wrapped unlinked chat denied' | Out-Null
    $firstReplay = @{messageId=$agentFirst.Message.messageId;text=$agentFirst.Message.text}
    Assert-ChatState (Expect-Http (Invoke-Http /api/chat/messages $firstReplay $agentFirst.Cookie) @(200) 'Existing message can confirm in unlinked wrapped chat') $agentFirst $agentFirstID wrap_up
    Test-LegacyMessageGuard $a $agentFirst $agentFirstID
    Assert-PersistedWrap $a $agentFirst $agentFirstID $false $false
    Complete-WithDisposition $a (Get-AgentWrap $a $agentFirstID)
    Invoke-End $agentFirst @(409) | Out-Null
    Assert-ChatState (Get-GuestView $agentFirst) $agentFirst $agentFirstID completed
    Assert-PersistedWrap $a $agentFirst $agentFirstID $false $false -Completed

    $racing = New-Visitor $a 'Race visitor End against Agent wrap and fresh chat message.'
    $racingID = Wait-ChatLink $racing
    $raceActive = Resolve-ActiveChat $a $racingID
    $raceMessage = New-ChatMessage 'Synthetic racing guest message.'
    $race = Invoke-Calls @(
        (New-Call /api/chat/end @{expectedThreadId=$racing.Thread} $racing.Cookie),
        (New-Call /api/agent/wrap @{id=$raceActive.id;revision=$raceActive.revision} $a.Agent),
        (New-Call /api/chat/messages $raceMessage $racing.Cookie)
    )
    $visitorWon = $race[0].status -eq 200 -and $race[1].status -eq 409
    $agentWon = $race[0].status -eq 409 -and $race[1].status -eq 200
    if (!$visitorWon -and !$agentWon) { throw "End and Agent wrap failed to serialize: $($race[0].status), $($race[1].status)." }
    Expect-Http $race[2] @(200,409) 'Concurrent message either commits before wrap or is refused' | Out-Null
    $raceView = Get-GuestView $racing
    Assert-ChatState $raceView $racing $racingID wrap_up
    if ($race[2].status -eq 200) {
        Assert-ChatMessage $raceView $raceMessage visitor
        $message = @($raceView.messages | Where-Object id -CEQ $raceMessage.messageId)[0]
        $history = Wait-ProjectedEvent $a $racingID 'interaction.wrap_up' 4
        if ([DateTimeOffset] $message.createdAt -gt [DateTimeOffset] $history.occurredAt) { throw 'Concurrent message committed after wrap-up.' }
    } elseif ($raceView.messages.id -contains $raceMessage.messageId) { throw 'A refused concurrent message reached the transcript.' }
    Assert-PersistedWrap $a $racing $racingID $visitorWon $true
    Complete-WithDisposition $a (Get-AgentWrap $a $racingID)

    $abandoned = New-Visitor $b 'Previously left B queue cannot be ended.'
    $abandonedID = Wait-ChatLink $abandoned
    Expect-Http (Invoke-Http /api/chat/leave @{expectedThreadId=$abandoned.Thread} $abandoned.Cookie) @(200) 'Prior visitor leave retained' | Out-Null
    Invoke-End $abandoned @(409) | Out-Null
    Assert-ChatState (Get-GuestView $abandoned) $abandoned $abandonedID abandoned
    Assert-ChatState (Get-GuestView $other) $other $otherID active
    if ($Browser) {
        $ui = New-Visitor $a 'End leaves browser transcript literal <em>markup</em>.'
        $uiID = Wait-ChatLink $ui
        Resolve-ActiveChat $a $uiID | Out-Null
        Test-ChatEndBrowser $ui $other $a
        Assert-ChatState (Invoke-End $ui) $ui $uiID completed
        Assert-PersistedWrap $a $ui $uiID $true $true -Completed
        Assert-CompletedEvidence $a $ui $uiID $qualityA
        Assert-ChatState (Get-GuestView $other) $other $otherID active
    }
    Write-Output 'Chat End API, exact replay, link restoration, old-message SQL guard, race, dispositions, Quality and projected reporting passed.'

    if ($RestartTenant) {
        $currentPod = Get-V2TenantPod $ExpectedDigest
        if ($currentPod.metadata.uid -cne $originalPod.metadata.uid) { throw 'The verified V2 tenant pod changed before the requested restart.' }
        Write-Output "Restarting exact V2 Platform tenant deployment with original pod $($originalPod.metadata.uid)."
        Stop-Tunnel platform-tenant
        Invoke-Kube -n $namespace rollout restart deployment/platform-tenant | Out-Null
        Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=85s | Out-Null
        $replacement = Get-V2TenantPod $ExpectedDigest
        if ($replacement.metadata.uid -ceq $originalPod.metadata.uid -or
            $replacement.status.containerStatuses[0].imageID -cne $originalPod.status.containerStatuses[0].imageID) { throw 'Tenant restart did not replace exactly its V2 image pod.' }
        Wait-Health platform-tenant 28443
        Assert-ChatState (Invoke-End $primary) $primary $primaryID completed
        Assert-PersistedWrap $a $primary $primaryID $true $true -Completed
        Invoke-End $agentFirst @(409) | Out-Null
        Assert-CompletedEvidence $a $primary $primaryID $qualityA
        Write-Output "Verified tenant replacement $($replacement.metadata.uid) and durable exact visitor End replay."
    }
    if ((Get-ExternalInventory) -cne $externalBefore -or (Get-Dependencies) -cne $dependenciesBefore) {
        throw 'V1 metadata, default kubeconfig or protected V2 dependencies changed during Chat End verification.'
    }
    Write-Output "Chat End QA passed. Protected inventory matched. Synthetic tenants retained in $($a.Slug) and $($b.Slug)."
} finally {
    foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $directory = Get-Item -LiteralPath $scratch
        if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified Chat End QA directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}
