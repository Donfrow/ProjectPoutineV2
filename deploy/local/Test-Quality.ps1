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
$run = 'quality-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$transport = Join-Path $scratch 'https.js'
$ca = Join-Path $scratch 'ca.pem'
$tunnels = @{}
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=80s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes quality QA failed for $($args[0])." }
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
        req.setTimeout(14000, () => req.destroy(new Error('timeout')))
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
    if ($LASTEXITCODE -ne 0) { throw 'Quality HTTPS harness failed.' }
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
    if ($LASTEXITCODE -ne 0) { throw 'Quality database verification failed.' }
    return $output
}

function New-QualityTenant([string] $Suffix) {
    $slug = "$run-$Suffix"
    $email = 'quality-admin@example.invalid'
    $password = 'QualityQa!' + [Guid]::NewGuid().ToString('N')
    $tenant = Expect-Http (Invoke-Http /api/tenants @{slug=$slug;name="Quality QA $Suffix";email=$email;password=$password;displayName="Quality Admin $Suffix"} -Operator) @(201) 'Create synthetic quality tenant'
    $login = Invoke-Http /api/login @{tenant=$slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in tenant Admin' | Out-Null
    $admin = $login.cookie
    $qualityEmail = 'reviewer@example.invalid'
    $qualityPassword = 'QualityQa!' + [Guid]::NewGuid().ToString('N')
    $reviewer = Expect-Http (Invoke-Http /api/admin/operations/users @{role='quality';email=$qualityEmail;password=$qualityPassword;displayName="Quality Reviewer $Suffix"} $admin) @(201) 'Create dedicated Quality reviewer'
    $quality = Invoke-Http /api/login @{tenant=$slug;email=$qualityEmail;password=$qualityPassword}
    $qualitySession = Expect-Http $quality @(200) 'Sign in Quality reviewer'
    if ($qualitySession.role -ne 'quality') { throw 'Signed-in account is not a Quality reviewer.' }
    $agentEmail = 'quality-agent@example.invalid'
    $agentPassword = 'QualityQa!' + [Guid]::NewGuid().ToString('N')
    $agent = Expect-Http (Invoke-Http /api/admin/agents @{email=$agentEmail;password=$agentPassword;displayName="Chat QA Agent $Suffix"} $admin) @(201) 'Create synthetic Agent'
    $agentLogin = Invoke-Http /api/login @{tenant=$slug;email=$agentEmail;password=$agentPassword}
    Expect-Http $agentLogin @(200) 'Agent sign-in' | Out-Null
    $queue = Expect-Http (Invoke-Http /api/admin/queues @{name="Quality review $Suffix"} $admin) @(201) 'Create quality review queue'
    Expect-Http (Invoke-Http /api/admin/members @{queueId=$queue.id;agentId=$agent.id} $admin) @(200) 'Assign Agent to a single queue' | Out-Null
    return @{Id=$tenant.id;Slug=$slug;Admin=$admin;Quality=$quality.cookie;Reviewer=$reviewer.id;Agent=$agentLogin.cookie;Queue=$queue.id}
}

function New-Proof {
    $bytes = [byte[]]::new(32)
    $provider = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $provider.GetBytes($bytes) } finally { $provider.Dispose() }
    return [Convert]::ToBase64String($bytes).TrimEnd('=').Replace('+','-').Replace('/','_')
}

function Start-QualityChat($Tenant, [string] $Suffix) {
    $invite = Expect-Http (Invoke-Http /api/admin/chat/invites @{queueId=$Tenant.Queue} $Tenant.Admin) @(201) 'Invite synthetic Quality chat visitor'
    $text = "Synthetic Quality visitor $Suffix, literal <em>chat text</em>."
    $start = @{inviteToken=$invite.token;proof=(New-Proof);messageId=[Guid]::NewGuid().ToString();text=$text}
    $visit = Invoke-Http /api/chat/start $start
    Expect-Http $visit @(201) 'Visit own invited chat' | Out-Null
    $work = $null
    for ($attempt=0;$attempt -lt 35;$attempt++) {
        $admin = Expect-Http (Invoke-Http /api/admin -Cookie $Tenant.Admin) @(200) 'Read owning synthetic routing queue'
        if ($admin.interactions.Count -eq 1 -and $admin.interactions[0].queueId -eq $Tenant.Queue -and $admin.interactions[0].subject -eq 'Web chat') {
            $work = $admin.interactions[0]
            break
        }
        if ($admin.interactions.Count) { throw 'Unexpected routing scope in quality fixture.' }
        Start-Sleep -Milliseconds 250
    }
    if (!$work) { throw 'Synthetic Quality chat did not reach routing.' }
    Expect-Http (Invoke-Http /api/agent/availability @{available=$true} $Tenant.Agent) @(200) 'Make Quality fixture Agent available' | Out-Null
    $offer = (Expect-Http (Invoke-Http /api/agent/next @{} $Tenant.Agent) @(200) 'Offer synthetic Quality chat').work
    if ($offer.id -ne $work.id) { throw 'Quality fixture offered a different interaction.' }
    $active = (Expect-Http (Invoke-Http /api/agent/accept @{id=$offer.id;revision=$offer.revision} $Tenant.Agent) @(200) 'Accept synthetic Quality chat').work
    $reply = @{messageId=[Guid]::NewGuid().ToString();text="Synthetic Quality agent reply $Suffix."}
    Expect-Http (Invoke-Http "/api/agent/chat/$($work.id)/messages" $reply $Tenant.Agent) @(200) 'Agent records synthetic evidence message' | Out-Null
    return @{Id=$work.id;Revision=$active.revision;Visitor=$visit.cookie;Message=$start;Reply=$reply}
}

function Complete-QualityChat($Tenant, $Chat) {
    $wrap = (Expect-Http (Invoke-Http /api/agent/wrap @{id=$Chat.Id;revision=$Chat.Revision} $Tenant.Agent) @(200) 'Wrap Quality review fixture').work
    Expect-Http (Invoke-Http /api/agent/complete @{id=$Chat.Id;revision=$wrap.revision} $Tenant.Agent) @(200) 'Complete Quality review fixture' | Out-Null
}

function Get-AuditCount($Tenant, $Chat) {
    foreach ($id in @($Tenant.Id,$Tenant.Reviewer,$Chat.Id)) { Assert-UUID $id }
    return [int] (Invoke-Database "SELECT count(*) FROM v2_quality.evidence_audit WHERE tenant_id='$($Tenant.Id)' AND reviewer_id='$($Tenant.Reviewer)' AND interaction_id='$($Chat.Id)';")
}

function Assert-Evidence($View, $Chat) {
    if ($View.interactionId -ne $Chat.Id -or $View.messages.Count -ne 2) { throw 'Unexpected exact evidence interaction or transcript length.' }
    if ($View.messages[0].id -ne $Chat.Message.messageId -or $View.messages[0].text -cne $Chat.Message.text -or
        $View.messages[0].author -ne 'visitor' -or !$View.messages[0].createdAt -or
        $View.messages[1].id -ne $Chat.Reply.messageId -or $View.messages[1].text -cne $Chat.Reply.text -or
        $View.messages[1].author -ne 'agent' -or !$View.messages[1].createdAt) {
        throw 'Evidence did not return the two exact ordered fixture messages.'
    }
}

function Assert-Grade($Grade, $Card) {
    if ($Grade.earned -ne 8 -or $Grade.possible -ne 10 -or [Math]::Abs([double] $Grade.score - 80) -gt 0.0001 -or
        $Grade.scorecardId -ne $Card.id -or $Grade.version -ne 1) {
        throw 'Exact 8 of 10 grade did not remain pinned to rubric version 1.'
    }
}

function Test-EvidenceAuditFailure($Tenant, $Chat) {
    foreach ($id in @($Tenant.Id,$Tenant.Reviewer,$Chat.Id)) { Assert-UUID $id }
    if ($Tenant.Slug -cne "$run-a" -or $Tenant.Slug -cnotmatch '^quality-qa-[a-f0-9]{12}-a$') {
        throw 'Refusing to lock a reviewer outside this exact synthetic tenant fixture.'
    }
    $before = Get-AuditCount $Tenant $Chat
    $lockInput = Join-Path $scratch 'lock.sql'
    $lockOutput = Join-Path $scratch 'lock.out'
    $lockError = Join-Path $scratch 'lock.err'
    @"
\set ON_ERROR_STOP on
BEGIN;
SELECT u.id FROM v2_identity.users AS u JOIN v2_identity.tenants AS t ON u.tenant_id=t.id
WHERE t.slug='$($Tenant.Slug)' AND t.id='$($Tenant.Id)' AND u.id='$($Tenant.Reviewer)' AND u.role='quality'
  AND EXISTS (SELECT 1 FROM v2_routing.interactions i WHERE i.tenant_id=t.id AND i.id='$($Chat.Id)' AND i.state='completed')
FOR UPDATE OF u;
\echo quality-qa-lock-acquired
SELECT pg_sleep(12);
COMMIT;
\echo quality-qa-lock-released
"@ | Set-Content -LiteralPath $lockInput -Encoding ASCII
    $shell = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB'
    $argsList = @('--kubeconfig',('"{0}"' -f $kubeconfig),'--context',$context,'-n',$namespace,
        'exec','-i','postgres-0','--','sh','-ec',('"{0}"' -f $shell))
    $process = Start-Process -FilePath $kubectl -ArgumentList $argsList -WindowStyle Hidden -PassThru `
        -RedirectStandardInput $lockInput -RedirectStandardOutput $lockOutput -RedirectStandardError $lockError
    try {
        $locked = $false
        for ($i=0;$i -lt 65 -and !$process.HasExited;$i++) {
            $lines = @(Get-Content -LiteralPath $lockOutput -ErrorAction SilentlyContinue)
            if ($lines -contains 'quality-qa-lock-acquired' -and $lines -contains $Tenant.Reviewer) { $locked = $true; break }
            Start-Sleep -Milliseconds 50
        }
        if (!$locked) { throw 'Could not establish the exact reviewer FK lock for fault injection.' }
        $blocked = Invoke-Http "/api/quality/evidence/$($Chat.Id)" -Cookie $Tenant.Quality
        Expect-Http $blocked @(503) 'No transcript released when the evidence audit cannot commit' | Out-Null
        if ($blocked.value.messages -or $blocked.value.evaluation -or $blocked.value.interactionId) {
            throw 'Audit failure response exposed evidence.'
        }
        if (!$process.WaitForExit(6000) -or (Get-Content -LiteralPath $lockOutput) -notcontains 'quality-qa-lock-released') {
            throw 'Synthetic reviewer lock did not release predictably.'
        }
        if ((Get-AuditCount $Tenant $Chat) -ne $before) { throw 'Failed audit request committed a partially authorized access.' }
        Write-Output 'Exact synthetic audit FK lock forced authorized evidence read to fail closed without a transcript or audit row.'
    } finally {
        if (!$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
    }
}

function Test-QualityDatabase($TenantA, $TenantB, $ChatA, $ChatB, [string] $CardID) {
    foreach ($id in @($TenantA.Id,$TenantB.Id,$ChatA.Id,$ChatB.Id,$CardID)) { Assert-UUID $id }
    $encoded = Invoke-Kube -n $namespace get secret platform-quality-db -o 'jsonpath={.data.dsn}'
    $dsn = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded))
    if ($dsn -cnotmatch '^postgres://v2_quality:([a-f0-9]{64})@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$') {
        throw 'Unexpected V2 quality runtime DB credential shape.'
    }
    $password = $Matches[1]
    $sql = @"
SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='v2_quality' AND NOT rolsuper AND NOT rolbypassrls)
   AND NOT EXISTS (SELECT 1 FROM pg_tables WHERE schemaname='v2_quality' AND tableowner='v2_quality')
   AND (SELECT count(*)=4 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='v2_quality' AND c.relname IN ('cards','revisions','evaluations','evidence_audit') AND c.relrowsecurity AND c.relforcerowsecurity)
   AND NOT has_table_privilege('v2_quality','v2_quality.revisions','UPDATE')
   AND NOT has_table_privilege('v2_quality','v2_quality.evaluations','UPDATE')
   AND NOT has_any_column_privilege('v2_quality','v2_quality.evidence_audit','SELECT')
   AND NOT has_table_privilege('v2_quality','v2_quality.evidence_audit','DELETE')
   AND NOT has_column_privilege('v2_quality','v2_chat.threads','proof_digest','SELECT')
   AND NOT has_column_privilege('v2_quality','v2_chat.invites','digest','SELECT')
   AND NOT has_column_privilege('v2_quality','v2_identity.users','password_hash','SELECT');
SELECT (SELECT array_agg(column_name::text ORDER BY ordinal_position)
        FROM information_schema.columns WHERE table_schema='v2_quality' AND table_name='evidence_audit')
        = ARRAY['tenant_id','id','reviewer_id','interaction_id','accessed_at']::text[]
   AND (SELECT count(*)=2 FROM v2_quality.evidence_audit WHERE tenant_id='$($TenantA.Id)' AND interaction_id='$($ChatA.Id)' AND accessed_at IS NOT NULL)
   AND (SELECT count(*)=1 FROM v2_quality.evaluations WHERE tenant_id='$($TenantA.Id)' AND interaction_id='$($ChatA.Id)'
        AND version=1 AND earned=8 AND possible=10);
\setenv PGPASSWORD $password
\connect postgresql://v2_quality@127.0.0.1:5432/poutine_v2?sslmode=disable
\setenv PGPASSWORD
SELECT current_user='v2_quality' AND session_user='v2_quality';
SELECT NOT EXISTS (SELECT 1 FROM v2_quality.cards) AND NOT EXISTS (SELECT 1 FROM v2_chat.messages);
BEGIN READ ONLY;
SELECT set_config('app.current_tenant','$($TenantA.Id)',true)='$($TenantA.Id)';
SELECT (SELECT count(*)=1 FROM v2_routing.interactions WHERE id='$($ChatA.Id)')
   AND (SELECT count(*)=2 FROM v2_quality.revisions WHERE card_id='$CardID')
   AND (SELECT count(*)=2 FROM v2_chat.messages m JOIN v2_chat.threads t ON (m.tenant_id,m.thread_id)=(t.tenant_id,t.id) WHERE t.interaction_id='$($ChatA.Id)')
   AND NOT EXISTS (SELECT 1 FROM v2_routing.interactions WHERE id='$($ChatB.Id)');
COMMIT;
BEGIN READ ONLY;
SELECT NOT EXISTS (SELECT 1 FROM v2_quality.cards);
SELECT set_config('app.current_tenant','$($TenantB.Id)',true)='$($TenantB.Id)';
SELECT (SELECT count(*)=1 FROM v2_routing.interactions WHERE id='$($ChatB.Id)')
   AND NOT EXISTS (SELECT 1 FROM v2_routing.interactions WHERE id='$($ChatA.Id)')
   AND NOT EXISTS (SELECT 1 FROM v2_quality.revisions WHERE card_id='$CardID')
   AND NOT EXISTS (SELECT 1 FROM v2_quality.evaluations WHERE interaction_id='$($ChatA.Id)');
ROLLBACK;
SELECT NOT EXISTS (SELECT 1 FROM v2_quality.cards);
"@
    $results = @(Invoke-Database $sql)
    if ($results.Count -ne 10 -or @($results | Where-Object {$_ -ne 't'}).Count) {
        throw 'Audit content shape, stored grade, database scope, role grants or RLS reset failed.'
    }
    Write-Output 'Actual Quality role login, RLS, content-free append-only audit and one immutable grade validated.'
}

function Test-QualityBrowser($Tenant, $Chat) {
    $chrome = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $driver = Join-Path $scratch 'browser.js'
    $config = @{
        chrome=$chrome;leaf=$leaf;url=$tenantBase;profile=(Join-Path $scratch 'browser-profile')
        cookie=$Tenant.Quality;interaction=$Chat.Id;visitorText=$Chat.Message.text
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
    const call = (method,params={}) => new Promise((resolve,reject)=>{
        const next = ++id
        const timer = setTimeout(()=>{socket.removeEventListener('message',receive);reject(new Error('Browser command timed out.'))},3000)
        const receive = event => {
            const reply=JSON.parse(event.data)
            if (reply.id!==next) return
            socket.removeEventListener('message',receive)
            clearTimeout(timer)
            if (reply.error) reject(new Error('Browser command failed.'))
            else resolve(reply.result)
        }
        socket.addEventListener('message',receive)
        socket.send(JSON.stringify({id:next,method,params}))
    })
    const evaluate=async expression=>{
        const reply=await call('Runtime.evaluate',{expression,returnByValue:true})
        if (reply.exceptionDetails) throw new Error('Browser evaluation failed.')
        return reply.result.value
    }
    const [name,value] = input.cookie.split('=')
    await call('Network.setCookie',{name,value,url:input.url,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    await call('Page.navigate',{url:input.url})
    const interaction=JSON.stringify(input.interaction)
    await waitFor(()=>evaluate('Array.from(document.querySelector("#quality-evidence-form").elements.interactionId.options).some(x=>x.value==='+interaction+')'),'Signed-in Quality worklist did not render its fixture.')
    await evaluate('(()=>{const form=document.querySelector("#quality-evidence-form");form.elements.interactionId.value='+interaction+';form.requestSubmit()})()')
    await waitFor(()=>evaluate('document.querySelector("#quality-score")?.innerText==="80%"'),'Pinned Quality grade did not render.')
    const verified=await evaluate('document.querySelector("#quality-messages").innerText.includes('+JSON.stringify(input.visitorText)+') && !document.querySelector("#quality-messages em") && document.querySelector("#quality-result-answers").innerText.includes("Greeted the visitor") && !document.querySelector("#quality-result-answers").innerText.includes("New version")')
    if (!verified) throw new Error('Quality did not show immutable prior rubric and plain-text evidence.')
    if (!await evaluate('document.querySelector("#admin").hidden && document.querySelector("#agent").hidden && document.documentElement.scrollWidth<=window.innerWidth+1')) {
        throw new Error('Quality UI exposed another workspace or overflowed at 390 CSS pixels.')
    }
    console.log('Chrome signed-in Quality worklist, audited transcript, pinned 80% grade and narrow layout passed.')
    await call('Browser.close').catch(()=>{})
}
run().catch(error=>{console.error(error.message);process.exitCode=1}).finally(()=>{
    if (socket?.readyState===WebSocket.OPEN) socket.close()
    if (chrome.exitCode===null) chrome.kill()
})
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $config | ConvertTo-Json -Compress | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw 'Optional Quality browser check failed.' }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to run quality QA outside the V2 local cluster.'
}
$externalBefore = Get-ExternalInventory
$dependenciesBefore = Get-Dependencies
New-Item -ItemType Directory -Path $scratch | Out-Null
try {
    Initialize-Transport
    $certificate = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    [IO.File]::WriteAllBytes($ca,[Convert]::FromBase64String($certificate))
    $encoded = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded))
    Wait-Health platform-system 28444 -Operator
    Wait-Health platform-tenant 28443

    Write-Output "Provisioning isolated Quality tenants $run-a and $run-b."
    $a = New-QualityTenant a
    $b = New-QualityTenant b
    $chatA = Start-QualityChat $a a
    $chatB = Start-QualityChat $b b
    Assert-UUID $chatA.Id
    Assert-UUID $chatB.Id
    $pathA = "/api/quality/evidence/$($chatA.Id)"
    $pathB = "/api/quality/evidence/$($chatB.Id)"
    $active = Expect-Http (Invoke-Http /api/quality -Cookie $a.Quality) @(200) 'Quality review queue while work is active'
    if ($active.items.Count) { throw 'Active interactions must not enter Quality review.' }
    Expect-Http (Invoke-Http $pathA -Cookie $a.Quality) @(404) 'No evidence while interaction is active' | Out-Null
    if ((Get-AuditCount $a $chatA) -ne 0) { throw 'Denied active evidence generated an access audit.' }
    Complete-QualityChat $a $chatA
    Complete-QualityChat $b $chatB
    $views = Expect-Http (Invoke-Http /api/quality -Cookie $a.Quality) @(200) 'Completed chats enter own quality queue'
    if ($views.items.Count -ne 1 -or $views.items[0].interactionId -ne $chatA.Id -or
        $views.items[0].queueId -ne $a.Queue -or !$views.items[0].completedAt -or $views.items[0].graded) {
        throw 'Completed, ungraded work did not appear in the correct tenant Quality queue.'
    }
    Expect-Http (Invoke-Http $pathA) @(401) 'Anonymous evidence denial' | Out-Null
    Expect-Http (Invoke-Http $pathA -Cookie $a.Agent) @(403) 'Agent cannot become a Quality reviewer' | Out-Null
    Expect-Http (Invoke-Http $pathA -Cookie $a.Admin) @(403) 'Admin cannot implicitly access Quality evidence' | Out-Null
    Expect-Http (Invoke-Http $pathA -Cookie $b.Quality) @(404) 'Foreign Quality evidence ID is unavailable' | Out-Null
    Expect-Http (Invoke-Http $pathB -Cookie $a.Quality) @(404) 'Reverse foreign Quality evidence denial' | Out-Null
    Expect-Http (Invoke-Http /api/admin -Cookie $a.Quality) @(403) 'Quality cannot administer tenant users' | Out-Null

    Test-EvidenceAuditFailure $a $chatA
    $before = Get-AuditCount $a $chatA
    $evidence = Expect-Http (Invoke-Http $pathA -Cookie $a.Quality) @(200) 'Read authorized completed transcript after audit recovers'
    Assert-Evidence $evidence $chatA
    if ($evidence.evaluation -or (Get-AuditCount $a $chatA) -ne ($before+1)) {
        throw 'Successful evidence read did not commit exactly one audit record before release.'
    }
    Assert-Evidence (Expect-Http (Invoke-Http $pathB -Cookie $b.Quality) @(200) 'Foreign tenant reviewer accesses its own completed evidence only') $chatB
    Write-Output 'Dedicated quality roles, completed-only evidence and positive/failing audit commit boundary passed.'

    $rubric = @(
        @{id='greeting';text='Greeted the visitor';weight=3}
        @{id='resolution';text='Resolved the request';weight=2}
        @{id='ending';text='Confirmed next steps';weight=5}
    )
    $cardA = Expect-Http (Invoke-Http /api/quality/scorecards @{name="Quality $run";questions=$rubric} $a.Quality) @(201) 'Create tenant A weighted rubric'
    $cardB = Expect-Http (Invoke-Http /api/quality/scorecards @{name="Quality $run";questions=$rubric} $b.Quality) @(201) 'Create independent tenant B rubric with matching name'
    Assert-UUID $cardA.id
    Assert-UUID $cardB.id
    if ($cardA.id -eq $cardB.id -or $cardA.head -ne 1 -or $cardA.revision.number -ne 1) {
        throw 'Rubric creation did not start an independent immutable version.'
    }
    $versions = "/api/quality/scorecards/$($cardA.id)/versions"
    Expect-Http (Invoke-Http "$versions/1" -Cookie $b.Quality) @(404) 'Foreign reviewer cannot read scorecard version by ID' | Out-Null
    $first = Expect-Http (Invoke-Http "$versions/1" -Cookie $a.Quality) @(200) 'Read immutable original rubric'
    $firstBytes = $first | ConvertTo-Json -Compress -Depth 20
    $currentA = @(
        @{id='greeting';text='New version A greeting';weight=9}
        @{id='resolution';text='New version A resolution';weight=2}
        @{id='ending';text='New version A ending';weight=1}
    )
    $currentB = @(
        @{id='greeting';text='New version B greeting';weight=10}
        @{id='resolution';text='New version B resolution';weight=3}
        @{id='ending';text='New version B ending';weight=2}
    )
    $versionRace = @(Invoke-Calls @(
        (New-Call $versions @{expectedHead=1;questions=$currentA} $a.Quality)
        (New-Call $versions @{expectedHead=1;questions=$currentB} $a.Quality)
    ))
    $created = @($versionRace | Where-Object status -eq 201)
    if ($created.Count -ne 1 -or $created[0].value.head -ne 2 -or @($versionRace | Where-Object status -eq 409).Count -ne 1) {
        throw 'Competing rubric versions did not resolve to one version and one stale conflict.'
    }
    $original = Expect-Http (Invoke-Http "$versions/1" -Cookie $a.Quality) @(200) 'Read version 1 after concurrent version 2'
    if (($original | ConvertTo-Json -Compress -Depth 20) -cne $firstBytes) { throw 'New rubric version changed earlier weights or text.' }
    $gradeBody = @{scorecardId=$cardA.id;version=1;answers=@{greeting=$true;resolution=$false;ending=$true}}
    $undefined = $gradeBody.Clone()
    $undefined.answers = @{greeting=$true;resolution=$false;ending=$null}
    Expect-Http (Invoke-Http "$pathA/evaluate" $undefined $a.Quality) @(422) 'Reject unset Boolean answer' | Out-Null
    $incomplete = $gradeBody.Clone()
    $incomplete.answers = @{greeting=$true;resolution=$false}
    Expect-Http (Invoke-Http "$pathA/evaluate" $incomplete $a.Quality) @(422) 'Reject missing rubric answer' | Out-Null
    $foreignCard = $gradeBody.Clone()
    $foreignCard.scorecardId = $cardB.id
    Expect-Http (Invoke-Http "$pathA/evaluate" $foreignCard $a.Quality) @(404) 'Reject foreign rubric on owned interaction' | Out-Null
    Expect-Http (Invoke-Http "$pathB/evaluate" $gradeBody $a.Quality) @(404) 'Reject owned rubric on foreign interaction' | Out-Null
    $graded = @(Invoke-Calls @(
        (New-Call "$pathA/evaluate" $gradeBody $a.Quality)
        (New-Call "$pathA/evaluate" $gradeBody $a.Quality)
    ))
    $saved = Expect-Http $graded[0] @(200) 'Submit weighted pinned grade'
    $same = Expect-Http $graded[1] @(200) 'Concurrent exact evaluation retry'
    Assert-Grade $saved $cardA
    Assert-Grade $same $cardA
    if (($saved | ConvertTo-Json -Compress -Depth 20) -cne ($same | ConvertTo-Json -Compress -Depth 20)) {
        throw 'Exact concurrent evaluation retries produced different immutable grades.'
    }
    $changed = $gradeBody.Clone()
    $changed.answers = @{greeting=$false;resolution=$true;ending=$true}
    Expect-Http (Invoke-Http "$pathA/evaluate" $changed $a.Quality) @(409) 'Conflicting rescore denied' | Out-Null
    $after = Expect-Http (Invoke-Http /api/quality -Cookie $a.Quality) @(200) 'Quality review list reports saved grade'
    if ($after.items.Count -ne 1 -or !$after.items[0].graded) { throw 'Quality review list did not advance to graded.' }
    $savedEvidence = Expect-Http (Invoke-Http $pathA -Cookie $a.Quality) @(200) 'Read exact evidence and saved evaluation'
    Assert-Evidence $savedEvidence $chatA
    Assert-Grade $savedEvidence.evaluation $cardA
    Test-QualityDatabase $a $b $chatA $chatB $cardA.id
    Write-Output 'Immutable prior rubric, competing card revisions, exact weighted grade and evaluation replay passed.'

    if ($Browser) { Test-QualityBrowser $a $chatA }
    $oldPod = Get-PlatformTenantPod
    Stop-Tunnel platform-tenant
    Invoke-Kube -n $namespace delete pod $oldPod.metadata.name --timeout=65s
    Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=70s
    $newPod = Get-PlatformTenantPod
    if ($newPod.metadata.uid -eq $oldPod.metadata.uid -or $newPod.status.containerStatuses[0].imageID -ne $oldPod.status.containerStatuses[0].imageID) {
        throw 'Exact V2 tenant pod image and recreation not proved.'
    }
    Wait-Health platform-tenant 28443
    $durable = Expect-Http (Invoke-Http $pathA -Cookie $a.Quality) @(200) 'Read durable Quality evidence after restart'
    Assert-Evidence $durable $chatA
    Assert-Grade $durable.evaluation $cardA
    $rubricAfter = Expect-Http (Invoke-Http "$versions/1" -Cookie $a.Quality) @(200) 'Read durable rubric after tenant restart'
    if (($rubricAfter | ConvertTo-Json -Compress -Depth 20) -cne $firstBytes -or
        (Get-ExternalInventory) -ne $externalBefore -or (Get-Dependencies) -ne $dependenciesBefore) {
        throw 'Rubric, V1 inventory, default kubeconfig or protected V2 dependencies changed.'
    }
    Write-Output "Quality evidence, evaluation, rubric and session persisted. V1/data unchanged. Synthetic fixtures retained for $run."
} finally {
    foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $directory = Get-Item -LiteralPath $scratch
        if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified Quality QA directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}

