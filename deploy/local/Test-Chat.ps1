[CmdletBinding()]
param([switch] $Browser)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$node = (Get-Command node.exe -CommandType Application).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$run = 'chat-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$transport = Join-Path $scratch 'https.js'
$ca = Join-Path $scratch 'ca.pem'
$tunnels = @{}
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=80s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes chat QA failed for $($args[0])." }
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
    foreach ($name in @('postgres','redis','jetstream','workflow','history-relay','history-projector','platform-system')) {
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
    if ($LASTEXITCODE -ne 0) { throw 'Chat HTTPS harness failed.' }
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

function Get-PlatformTenantPod {
    $items = (Invoke-Kube -n $namespace get pod -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items
    $pods = @($items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($pods.Count -ne 1 -or $pods[0].metadata.labels.'projectpoutine.version' -ne 'v2' -or
        $pods[0].metadata.name -notmatch '^platform-tenant-[a-z0-9]+-[a-z0-9]+$' -or !$pods[0].status.containerStatuses[0].ready) {
        throw 'Could not establish one Ready V2 tenant pod.'
    }
    return $pods[0]
}

function Invoke-Database([string] $SQL) {
    $shell = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB'
    $argsList = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,
        'exec','-i','postgres-0','--','sh','-ec',$shell)
    $output = $SQL | & $kubectl @argsList
    if ($LASTEXITCODE -ne 0) { throw 'Chat database verification failed.' }
    return $output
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
    return @{Id=$tenant.id;Slug=$slug;Admin=$login.cookie;Agent=$agentLogin.cookie;Queue=$queue.id}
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

function Get-OnlyChatWork($Tenant) {
    for ($attempt = 0; $attempt -lt 35; $attempt++) {
        $admin = Expect-Http (Invoke-Http /api/admin -Cookie $Tenant.Admin) @(200) 'Read synthetic tenant work'
        $matches = @($admin.interactions | Where-Object subject -eq 'Web chat')
        if ($matches.Count -eq 1 -and $admin.interactions.Count -eq 1 -and $matches[0].queueId -eq $Tenant.Queue) {
            return $matches[0]
        }
        if ($admin.interactions.Count) { throw 'Unexpected work count, queue or fixed chat subject.' }
        Start-Sleep -Milliseconds 250
    }
    throw 'The durable synthetic Web chat interaction did not attach to its intended queue.'
}

function Assert-ChatMessage($View, $Fixture, [string] $Author) {
    $items = @($View.messages | Where-Object id -eq $Fixture.messageId)
    if ($items.Count -ne 1 -or $items[0].text -cne $Fixture.text -or
        $items[0].author -ne $Author -or !$items[0].createdAt) {
        throw "Expected exactly one immutable $Author message with the fixture identity and display text."
    }
}

function Test-ChatDatabase($TenantA, $TenantB, [string] $ThreadA, [string] $ThreadB, [string] $WorkA) {
    foreach ($uuid in @($TenantA.Id,$TenantB.Id,$ThreadA,$ThreadB,$WorkA)) { Assert-UUID $uuid }
    $encoded = Invoke-Kube -n $namespace get secret platform-chat-db -o 'jsonpath={.data.dsn}'
    $dsn = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded))
    if ($dsn -cnotmatch '^postgres://v2_chat:([a-f0-9]{64})@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$') {
        throw 'Unexpected V2 chat runtime DB credential shape.'
    }
    $password = $Matches[1]
    $sql = @"
SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='v2_chat' AND NOT rolsuper AND NOT rolbypassrls)
   AND NOT EXISTS (SELECT 1 FROM pg_tables WHERE schemaname='v2_chat' AND tableowner='v2_chat')
   AND (SELECT count(*)=3 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='v2_chat' AND c.relname IN ('invites','threads','messages') AND c.relrowsecurity AND c.relforcerowsecurity)
   AND NOT has_table_privilege('v2_chat','v2_chat.messages','UPDATE')
   AND NOT has_table_privilege('v2_chat','v2_chat.messages','DELETE')
   AND NOT has_table_privilege('v2_chat','v2_routing.interactions','INSERT')
   AND NOT has_column_privilege('v2_chat','v2_identity.users','password_hash','SELECT')
   AND NOT has_table_privilege('v2_routing','v2_chat.messages','SELECT');
SELECT (SELECT count(*)=1 FROM v2_routing.interactions WHERE tenant_id='$($TenantA.Id)' AND id='$WorkA' AND state='completed' AND subject='Web chat')
   AND (SELECT count(*)=1 FROM v2_routing.outbox WHERE tenant_id='$($TenantA.Id)' AND interaction_id='$WorkA' AND event_kind='interaction.enqueued');
\setenv PGPASSWORD $password
\connect postgresql://v2_chat@127.0.0.1:5432/poutine_v2?sslmode=disable
\setenv PGPASSWORD
SELECT current_user='v2_chat' AND session_user='v2_chat';
SELECT NOT EXISTS (SELECT 1 FROM v2_chat.threads) AND NOT EXISTS (SELECT 1 FROM v2_chat.messages);
BEGIN READ ONLY;
SELECT set_config('app.current_tenant','$($TenantA.Id)',true)='$($TenantA.Id)';
SELECT (SELECT count(*)=1 FROM v2_chat.threads WHERE id='$ThreadA' AND interaction_id='$WorkA'
         AND octet_length(proof_digest)=32 AND expires_at-created_at BETWEEN interval '7 hours 59 minutes' AND interval '8 hours 1 minute')
   AND (SELECT count(*)=1 FROM v2_chat.invites WHERE queue_id=(SELECT queue_id FROM v2_chat.threads WHERE id='$ThreadA') AND octet_length(digest)=32)
   AND (SELECT count(*)>=3 FROM v2_chat.messages WHERE thread_id='$ThreadA')
   AND NOT EXISTS (SELECT 1 FROM v2_chat.threads WHERE id='$ThreadB');
COMMIT;
BEGIN READ ONLY;
SELECT NOT EXISTS (SELECT 1 FROM v2_chat.threads);
SELECT set_config('app.current_tenant','$($TenantB.Id)',true)='$($TenantB.Id)';
SELECT (SELECT count(*)=1 FROM v2_chat.threads WHERE id='$ThreadB')
   AND (SELECT count(*)=1 FROM v2_chat.messages WHERE thread_id='$ThreadB')
   AND NOT EXISTS (SELECT 1 FROM v2_chat.threads WHERE id='$ThreadA')
   AND NOT EXISTS (SELECT 1 FROM v2_chat.messages WHERE thread_id='$ThreadA');
ROLLBACK;
SELECT NOT EXISTS (SELECT 1 FROM v2_chat.threads);
"@
    $results = @(Invoke-Database $sql)
    if ($results.Count -ne 10 -or @($results | Where-Object { $_ -ne 't' }).Count) {
        throw 'Runtime role, digest-only storage, immutable transcript, tenant context or queue receipt check failed.'
    }
    Write-Output 'Actual chat DB role, FORCE RLS, invite/proof digest storage and one routed receipt passed.'
}

function Test-IntakeRecovery($Tenant, [string] $Thread, [string] $Work, [string] $Visitor) {
    foreach ($uuid in @($Tenant.Id,$Tenant.Queue,$Thread,$Work)) { Assert-UUID $uuid }
    if ($Tenant.Slug -cne "$run-b" -or $Tenant.Slug -cnotmatch '^chat-qa-[a-f0-9]{12}-b$') {
        throw 'Refusing to rewind a chat link outside its exact synthetic fixture.'
    }
    $sql = @"
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('$($Tenant.Id)'::uuid::text, 963634));
UPDATE v2_chat.threads AS t
SET interaction_id=NULL, attempts=0, next_attempt_at=clock_timestamp()
FROM v2_identity.tenants AS tenant, v2_routing.interactions AS i
WHERE tenant.id=t.tenant_id AND tenant.slug='$($Tenant.Slug)' AND t.tenant_id='$($Tenant.Id)'
  AND t.id='$Thread' AND t.queue_id='$($Tenant.Queue)' AND t.interaction_id='$Work'
  AND i.tenant_id=t.tenant_id AND i.id=t.interaction_id AND i.queue_id=t.queue_id
  AND i.subject='Web chat' AND i.external_id='chat:$Thread' AND i.state='pending'
RETURNING t.id;
COMMIT;
"@
    $cleared = @(Invoke-Database $sql | Where-Object {$_ -eq $Thread})
    if ($cleared.Count -ne 1) { throw 'The exact synthetic thread link was not rewound.' }
    for ($attempt=0;$attempt -lt 35;$attempt++) {
        $view = Expect-Http (Invoke-Http /api/chat -Cookie $Visitor) @(200) 'Observe repaired chat link'
        if ($view.threadId -ne $Thread) { throw 'Link repair changed the visitor thread identity.' }
        if ($view.interactionId -eq $Work -and (Get-OnlyChatWork $Tenant).id -eq $Work) {
            Write-Output 'Synthetic crash-after-intake recovery reused the original Router interaction.'
            return
        }
        if ($view.interactionId) { throw 'Link repair attached to a different interaction.' }
        Start-Sleep -Milliseconds 250
    }
    throw 'The exact synthetic chat receipt did not relink within the verification deadline.'
}

function Test-ChatBrowser([string] $VisitorCookie, [string] $AgentCookie, [string] $Interaction, [string] $ExistingReply) {
    Assert-UUID $Interaction
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $driver = Join-Path $scratch 'browser.js'
    $config = @{
        chrome='C:/Program Files/Google/Chrome/Application/chrome.exe';leaf=$leaf;url=$tenantBase
        profile=(Join-Path $scratch 'browser-profile');visitor=$VisitorCookie;agent=$AgentCookie;reply=$ExistingReply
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
    const compose=(selector,text)=>evaluate('(()=>{const f=document.querySelector('+JSON.stringify(selector)+');f.elements.text.value='+JSON.stringify(text)+';f.requestSubmit()})()')
    for(const cookie of [input.visitor,input.agent]){
        const [name,value]=cookie.split('=')
        await call('Network.setCookie',{name,value,url:input.url,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
    }
    const visitorText='Browser visitor rendered literal <em>text</em>.'
    const agentText='Browser agent posted a synthetic reply.'
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    await call('Page.navigate',{url:input.url+'/chat'})
    await waitFor(()=>messageShown('#chat-messages',input.reply),'Visitor page did not load the active chat.')
    await compose('#chat-form',visitorText)
    await waitFor(()=>messageShown('#chat-messages',visitorText),'Visitor browser message was not posted.')
    if(await evaluate('!!document.querySelector("#chat-messages em") || document.documentElement.scrollWidth>window.innerWidth+1')) {
        throw new Error('Visitor Chat failed plain text or narrow layout.')
    }
    await call('Page.navigate',{url:input.url})
    await waitFor(()=>messageShown('#agent-chat-messages',visitorText),'Assigned Agent did not render the visitor message.')
    await compose('#agent-chat-form',agentText)
    await waitFor(()=>messageShown('#agent-chat-messages',agentText),'Agent browser reply was not posted.')
    await call('Page.navigate',{url:input.url+'/chat'})
    await waitFor(()=>messageShown('#chat-messages',agentText),'Visitor did not render the signed-in Agent reply.')
    console.log('Chrome visitor and Agent exchanged messages through both cookie realms. Narrow visitor layout and text rendering passed.')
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

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to verify chat outside the V2 local cluster.'
}
$externalBefore = Get-ExternalInventory
$dependenciesBefore = Get-Dependencies
New-Item -ItemType Directory -Path $scratch | Out-Null

try {
    Initialize-Transport
    $publicCA = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    [IO.File]::WriteAllBytes($ca,[Convert]::FromBase64String($publicCA))
    $encoded = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded))
    Wait-Health platform-system 28444 -Operator
    Wait-Health platform-tenant 28443

    Write-Output "Provisioning isolated synthetic chat tenants $run-a and $run-b."
    $a = New-ChatTenant a
    $b = New-ChatTenant b
    Expect-Http (Invoke-Http /api/admin/chat/invites @{queueId=$b.Queue} $a.Admin) @(404) 'Reject invitation for foreign queue' | Out-Null
    Expect-Http (Invoke-Http /api/admin/chat/invites @{queueId=$a.Queue} $a.Agent) @(403) 'Reject Agent invitation creation' | Out-Null
    Expect-Http (Invoke-Http /api/chat -Cookie $a.Admin) @(401) 'Admin cookie cannot open the visitor realm' | Out-Null
    Expect-Http (Invoke-Http /api/chat -Operator) @(404) 'Visitor route absent on System Admin origin' | Out-Null
    $inviteA = New-Invite $a
    $inviteB = New-Invite $b
    $startA = New-StartBody $inviteA 'Hello from the first synthetic visitor.'
    $startB = New-StartBody $inviteB 'Separate synthetic tenant conversation.'
    $invalid = $startA.Clone()
    $invalid.proof = 'invalid'
    Expect-Http (Invoke-Http /api/chat/start $invalid) @(422) 'Reject malformed visitor proof before intake' | Out-Null

    $starts = @(Invoke-Calls @((New-Call /api/chat/start $startA),(New-Call /api/chat/start $startA)))
    $threadA = Expect-Http $starts[0] @(201) 'Start synthetic chat'
    $exactReplay = Expect-Http $starts[1] @(201) 'Concurrent exact visitor start replay'
    $visitorA = $starts[0].cookie
    $visitorAReplay = $starts[1].cookie
    if (!$threadA.threadId -or $exactReplay.threadId -ne $threadA.threadId -or
        $visitorA -notlike '__Host-poutinev2-chat=*' -or $visitorAReplay -notlike '__Host-poutinev2-chat=*') {
        throw 'Concurrent start did not resolve to one chat thread and the separate visitor realm.'
    }
    $changedStart = $startA.Clone()
    $changedStart.text = 'Changed intake payload must not be accepted.'
    Expect-Http (Invoke-Http /api/chat/start $changedStart) @(409) 'Reject conflicting exact-invite replay payload' | Out-Null
    $differentProof = $startA.Clone()
    $differentProof.proof = New-Proof
    Expect-Http (Invoke-Http /api/chat/start $differentProof) @(401) 'Reject consumed invitation with different proof' | Out-Null
    $replyB = Invoke-Http /api/chat/start $startB
    $threadB = Expect-Http $replyB @(201) 'Start foreign-tenant synthetic chat'
    $visitorB = $replyB.cookie
    if ($threadA.threadId -eq $threadB.threadId -or $visitorB -notlike '__Host-poutinev2-chat=*') {
        throw 'Two tenant starts did not create distinct visitor threads.'
    }
    $swappedVisitor = "__Host-poutinev2-chat=$($a.Id).$($startB.proof)"
    Expect-Http (Invoke-Http /api/chat -Cookie $swappedVisitor) @(401) 'Visitor proof cannot cross tenant scope' | Out-Null
    Expect-Http (Invoke-Http /api/session -Cookie $visitorA) @(401) 'Visitor cookie cannot become a tenant session' | Out-Null
    Expect-Http (Invoke-Http /api/admin -Cookie $visitorA) @(401) 'Visitor cookie cannot gain tenant Admin access' | Out-Null
    $visitor = Expect-Http (Invoke-Http /api/chat -Cookie $visitorAReplay) @(200) 'Exact replay visitor session reads the same chat'
    Assert-ChatMessage $visitor $startA visitor
    if ($visitor.threadId -ne $threadA.threadId -or $visitor.messages.Count -ne 1) { throw 'Initial visit was duplicated.' }
    $workA = Get-OnlyChatWork $a
    $workB = Get-OnlyChatWork $b
    Assert-UUID $workA.id
    Assert-UUID $workB.id
    if ($threadA.interactionId -and $threadA.interactionId -ne $workA.id) { throw 'Visitor and Admin disagree on work identity.' }
    Expect-Http (Invoke-Http /api/admin/interactions @{externalId="chat:$($threadA.threadId)";queueId=$a.Queue;subject='Forbidden sender alias'} $a.Admin) @(422) 'Manual intake cannot forge a reserved chat receipt' | Out-Null
    Test-IntakeRecovery $b $threadB.threadId $workB.id $visitorB

    $agentPath = "/api/agent/chat/$($workA.id)"
    Expect-Http (Invoke-Http $agentPath -Cookie $a.Agent) @(404) 'Agent cannot read a pending conversation' | Out-Null
    Expect-Http (Invoke-Http /api/agent/availability @{available=$true} $a.Agent) @(200) 'Agent A goes available' | Out-Null
    $offer = (Expect-Http (Invoke-Http /api/agent/next @{} $a.Agent) @(200) 'Offer exact chat to Agent A').work
    if ($offer.id -ne $workA.id -or $offer.state -ne 'offered') { throw 'Chat did not enter the normal offer lifecycle.' }
    Expect-Http (Invoke-Http $agentPath -Cookie $a.Agent) @(404) 'An offer does not grant transcript access' | Out-Null
    $active = (Expect-Http (Invoke-Http /api/agent/accept @{id=$offer.id;revision=$offer.revision} $a.Agent) @(200) 'Agent accepts chat through routing').work
    if ($active.id -ne $workA.id -or $active.state -ne 'active') { throw 'Chat was not active after accept.' }
    $unassignedEmail = 'other-chat-agent@example.invalid'
    $unassignedPassword = 'ChatQa!' + [Guid]::NewGuid().ToString('N')
    Expect-Http (Invoke-Http /api/admin/agents @{email=$unassignedEmail;displayName='Unassigned QA Agent';password=$unassignedPassword} $a.Admin) @(201) 'Create unassigned same-tenant Agent' | Out-Null
    $unassigned = Invoke-Http /api/login @{tenant=$a.Slug;email=$unassignedEmail;password=$unassignedPassword}
    Expect-Http $unassigned @(200) 'Sign in unassigned same-tenant Agent' | Out-Null
    Expect-Http (Invoke-Http $agentPath -Cookie $unassigned.cookie) @(404) 'Same-tenant unassigned Agent cannot read another Agent chat' | Out-Null
    Expect-Http (Invoke-Http $agentPath -Cookie $b.Agent) @(404) 'Foreign Agent cannot read active thread by ID' | Out-Null
    Expect-Http (Invoke-Http $agentPath -Cookie $a.Admin) @(403) 'Admin role cannot impersonate active Agent' | Out-Null
    Expect-Http (Invoke-Http $agentPath -Cookie $visitorA) @(401) 'Visitor cannot enter Agent transcript API' | Out-Null
    Expect-Http (Invoke-Http "/api/agent/chat/$($workB.id)" -Cookie $a.Agent) @(404) 'Agent cannot read foreign thread' | Out-Null
    $agentView = Expect-Http (Invoke-Http $agentPath -Cookie $a.Agent) @(200) 'Current assigned Agent opens chat'
    Assert-ChatMessage $agentView $startA visitor

    $visitorMessage = New-ChatMessage 'A visitor follow-up with a stable message ID.'
    $agentReply = New-ChatMessage 'The assigned agent has replied.'
    $visitorPosts = @(Invoke-Calls @(
        (New-Call /api/chat/messages $visitorMessage $visitorA)
        (New-Call /api/chat/messages $visitorMessage $visitorAReplay)
    ))
    foreach ($post in $visitorPosts) { Expect-Http $post @(200) 'Concurrent idempotent visitor append' | Out-Null }
    $replies = @(Invoke-Calls @(
        (New-Call "$agentPath/messages" $agentReply $a.Agent)
        (New-Call "$agentPath/messages" $agentReply $a.Agent)
    ))
    foreach ($reply in $replies) { Expect-Http $reply @(200) 'Concurrent idempotent Agent reply' | Out-Null }
    $wrongReply = $agentReply.Clone()
    $wrongReply.text = 'A different reply cannot reuse the same receipt.'
    Expect-Http (Invoke-Http "$agentPath/messages" $wrongReply $a.Agent) @(409) 'Reject conflicting Agent reply receipt' | Out-Null
    Expect-Http (Invoke-Http "$agentPath/messages" $agentReply $b.Agent) @(404) 'Foreign Agent cannot append by ID' | Out-Null
    $agentView = Expect-Http (Invoke-Http $agentPath -Cookie $a.Agent) @(200) 'Read Agent transcript after receipt retries'
    $visitor = Expect-Http (Invoke-Http /api/chat -Cookie $visitorA) @(200) 'Read visitor transcript'
    foreach ($view in @($agentView,$visitor)) {
        Assert-ChatMessage $view $startA visitor
        Assert-ChatMessage $view $visitorMessage visitor
        Assert-ChatMessage $view $agentReply agent
        if ($view.messages.Count -ne 3) { throw 'Chat receipts did not deduplicate monotonically.' }
    }
    $foreign = Expect-Http (Invoke-Http /api/chat -Cookie $visitorB) @(200) 'Foreign visitor transcript remains separate'
    Assert-ChatMessage $foreign $startB visitor
    if ($foreign.threadId -ne $threadB.threadId -or $foreign.messages.Count -ne 1) { throw 'Foreign visitor saw another tenant transcript.' }
    Write-Output 'Two tenant and cookie realms, fixed-label exactly-once routing, active Agent scope, and chat receipt replay passed.'

    if ($Browser) { Test-ChatBrowser $visitorA $a.Agent $workA.id $agentReply.text }
    $racingReply = New-ChatMessage 'QA reply racing a wrap.'
    $snapshot = (Expect-Http (Invoke-Http /api/agent -Cookie $a.Agent) @(200) 'Read current routing revision').work
    $race = @(Invoke-Calls @(
        (New-Call "$agentPath/messages" $racingReply $a.Agent)
        (New-Call /api/agent/wrap @{id=$snapshot.id;revision=$snapshot.revision} $a.Agent)
    ))
    if ($race[0].status -notin @(200,404,409)) { throw 'Reply-vs-wrap race returned an unexpected result.' }
    $wrapped = (Expect-Http $race[1] @(200) 'Wrap accepted work during chat reply race').work
    if ($wrapped.state -ne 'wrap_up') { throw 'Interaction remained active after wrap-up.' }
    $closed = Expect-Http (Invoke-Http /api/chat -Cookie $visitorA) @(200) 'Visitor reads readonly transcript in wrap-up'
    if ($closed.state -ne 'wrap_up') { throw 'Visitor did not see the terminal read-only gate at wrap-up.' }
    $raced = @($closed.messages | Where-Object id -eq $racingReply.messageId)
    if (($race[0].status -eq 200 -and $raced.Count -ne 1) -or ($race[0].status -ne 200 -and $raced.Count -ne 0)) {
        throw 'Concurrent reply result did not agree with the committed transcript.'
    }
    Expect-Http (Invoke-Http /api/chat/messages (New-ChatMessage 'Visitor may no longer append.') $visitorA) @(409) 'Visitor cannot append at wrap-up' | Out-Null
    Expect-Http (Invoke-Http "$agentPath/messages" (New-ChatMessage 'Agent may no longer append.') $a.Agent) @(404) 'Agent cannot append at wrap-up' | Out-Null
    Expect-Http (Invoke-Http $agentPath -Cookie $a.Agent) @(404) 'Agent loses transcript access in wrap-up' | Out-Null
    Expect-Http (Invoke-Http /api/agent/complete @{id=$wrapped.id;revision=$wrapped.revision} $a.Agent) @(200) 'Complete wrapped chat' | Out-Null
    $completed = Expect-Http (Invoke-Http /api/chat -Cookie $visitorA) @(200) 'Read closed visitor transcript'
    if ($completed.state -ne 'completed') { throw 'Visitor state did not reflect completed work.' }
    Test-ChatDatabase $a $b $threadA.threadId $threadB.threadId $workA.id
    $beforeRestart = $completed | ConvertTo-Json -Compress -Depth 20

    $oldPod = Get-PlatformTenantPod
    Stop-Tunnel platform-tenant
    Invoke-Kube -n $namespace delete pod $oldPod.metadata.name --timeout=65s
    Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=70s
    $newPod = Get-PlatformTenantPod
    if ($oldPod.metadata.uid -eq $newPod.metadata.uid -or
        $oldPod.status.containerStatuses[0].imageID -ne $newPod.status.containerStatuses[0].imageID) {
        throw 'Chat tenant restart or immutable image identity was not proved.'
    }
    Wait-Health platform-tenant 28443
    $persisted = Expect-Http (Invoke-Http /api/chat -Cookie $visitorA) @(200) 'Read durable visitor transcript after recreation'
    if (($persisted | ConvertTo-Json -Compress -Depth 20) -cne $beforeRestart) { throw 'Visitor session or transcript changed on restart.' }
    if ((Get-OnlyChatWork $a).id -ne $workA.id -or (Get-ExternalInventory) -ne $externalBefore -or
        (Get-Dependencies) -ne $dependenciesBefore) {
        throw 'Routing receipt, V1 metadata, kubeconfig or protected V2 dependencies changed during chat QA.'
    }
    Write-Output "Event order, wrap fencing, durable chat and V1/dependency isolation passed. Synthetic fixtures retained for $run."
} finally {
    foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $directory = Get-Item -LiteralPath $scratch
        if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified chat QA directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}
